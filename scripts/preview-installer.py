"""Preview the real macOS installer with installed CLIs in a retained, fresh TEST profile."""
import argparse
from contextvars import ContextVar
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import signal
import stat
import subprocess
import sys
import tarfile
import tempfile
import threading

REPO = '777genius/agent-notifications'
TOOLS = ('bash sh env python3 node tar gzip unzip zip mktemp rm cat cp mv chmod mkdir rmdir ln '
         'uname tr wc head cmp grep sed awk dirname basename find sort sha256sum shasum '
         'cut xargs sleep date stat diff touch readlink dd od git codesign xattr file sips iconutil').split()
PRIVATE_KEYS = ('HOME USERPROFILE APPDATA LOCALAPPDATA XDG_CONFIG_HOME XDG_CACHE_HOME '
                'XDG_DATA_HOME XDG_STATE_HOME XDG_RUNTIME_DIR XDG_CONFIG_DIRS XDG_DATA_DIRS '
                'CODEX_HOME CLAUDE_HOME CLAUDE_CONFIG_DIR TMPDIR TMP TEMP '
                'OPENCODE_CONFIG_DIR GEMINI_CLI_HOME QODER_CONFIG_DIR').split()


_PREPARATION = ContextVar('preview_preparation', default=None)


class Preparation:
    """Own startup output only; release the terminal before interactive setup."""
    def __init__(self, log_path, plain=False, stream=None, environment=None):
        self.log_path = log_path
        self.stream = stream if stream is not None else sys.stdout
        environment = os.environ if environment is None else environment
        self.verbose = environment.get('BOOTSTRAP_VERBOSE') == '1'
        self.rich = (not plain and not self.verbose and self.stream.isatty() and
                     environment.get('TERM', '') not in ('', 'dumb') and
                     not bool(environment.get('NO_COLOR')))
        self.stopped = threading.Event()
        self.lock = threading.Lock()
        self.label = ''
        self.frame = 0
        self.worker = None

    def __enter__(self):
        self.log = self.log_path.open('a', encoding='utf-8')
        self.log_path.chmod(0o600)
        self.token = _PREPARATION.set(self)
        self.stream.write('TEST preview: isolated profile; installation only (delivery unverified).\n')
        self.stage('Checking preview source')
        if self.rich:
            self.worker = threading.Thread(target=self._animate, name='preview-preparation', daemon=True)
            self.worker.start()
        return self

    def _render(self):
        frame = '|/-\\'[self.frame % 4]
        self.frame += 1
        self.stream.write('\r\x1b[2K  \x1b[36m'+frame+'\x1b[0m '+self.label+'...')
        self.stream.flush()

    def _animate(self):
        while not self.stopped.wait(0.12):
            with self.lock:
                self._render()

    def stage(self, label):
        with self.lock:
            self.label = label
            self.log.write('Stage: '+label+'\n')
            self.log.flush()
            if self.rich:
                self._render()  # The first frame must precede any slow operation.
            else:
                self.stream.write(label+'...\n')
                self.stream.flush()

    def detail(self, value):
        self.log.write(value+'\n')
        self.log.flush()
        if self.verbose:
            self.stream.write(value+'\n')
            self.stream.flush()

    def __exit__(self, kind, error, traceback):
        self.stopped.set()
        if self.worker is not None:
            self.worker.join()
        with self.lock:
            if self.rich:
                self.stream.write('\r\x1b[2K')
                self.stream.flush()
        if error is not None:
            self.log.write(('Preparation cancelled' if kind is KeyboardInterrupt else 'Preparation failed')+
                           ': '+str(error)+'\n')
        _PREPARATION.reset(self.token)
        self.log.close()


def detail(value):
    preparation = _PREPARATION.get()
    if preparation is None:
        print(value, flush=True)
    else:
        preparation.detail(value)


def run_command(*args, **kwargs):
    preparation = _PREPARATION.get()
    if preparation is None:
        return subprocess.run(*args, **kwargs)
    preparation.detail('$ '+shlex.join(str(value) for value in args[0]))
    check = kwargs.pop('check', False)
    captured = kwargs.get('capture_output', False)
    if not captured:
        kwargs.setdefault('stdout', subprocess.PIPE if preparation.verbose else preparation.log)
        kwargs.setdefault('stderr', subprocess.PIPE if preparation.verbose else preparation.log)
    kwargs.setdefault('stdin', subprocess.DEVNULL)
    preparation.log.flush()
    timeout = kwargs.pop('timeout', None)
    if captured:
        kwargs.pop('capture_output')
        kwargs['stdout'] = kwargs['stderr'] = subprocess.PIPE
    # Preparation never reads interactive input. A separate process group lets
    # cancellation stop a builder and its children before releasing the terminal.
    with subprocess.Popen(*args, start_new_session=True, **kwargs) as process:
        try:
            stdout, stderr = process.communicate(timeout=timeout)
        except BaseException as error:
            try:
                os.killpg(process.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
            try:
                stdout, stderr = process.communicate(timeout=2)
            except subprocess.TimeoutExpired:
                # The leader may still be alive or a descendant may hold pipes.
                pass
            finally:
                # A reaped leader does not prove its group stopped. In particular,
                # redirected log output lets a TERM-resistant descendant outlive
                # communicate(). Escalate this command's private group regardless.
                try:
                    os.killpg(process.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
            stdout, stderr = process.communicate()
            for output in (stdout, stderr):
                if output:
                    preparation.detail(output.decode(errors='replace') if isinstance(output, bytes) else output)
            if isinstance(error, subprocess.TimeoutExpired):
                error.output, error.stderr = stdout, stderr
            raise
        result = subprocess.CompletedProcess(process.args, process.returncode, stdout, stderr)
    for output in (result.stdout, result.stderr):
        if output:
            preparation.detail(output.decode(errors='replace') if isinstance(output, bytes) else output)
    if check:
        result.check_returncode()
    return result


def command_output(*args, **kwargs):
    return run_command(*args, stdout=subprocess.PIPE, check=True, **kwargs).stdout


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def private_directory(path):
    if path.is_symlink():
        raise ValueError('TEST state directory must not be a symlink')
    path.mkdir(parents=True, exist_ok=True, mode=0o700)
    identity = path.stat()
    if identity.st_uid != os.getuid() or stat.S_IMODE(identity.st_mode) & 0o077:
        raise ValueError('TEST state directory must be owned by you with mode 700: '+str(path))
    return path.resolve()


def source_identity(root, expected=None):
    env = {'PATH': '/usr/bin:/bin', 'GIT_CONFIG_NOSYSTEM': '1', 'GIT_CONFIG_GLOBAL': '/dev/null'}
    sha = command_output(['/usr/bin/git', '-C', str(root), 'rev-parse', 'HEAD'], env=env, text=True).strip()
    if not re.fullmatch('[0-9a-f]{40}', sha) or expected and sha != expected:
        raise ValueError('Repository HEAD changed during preview preparation')
    run_command(['/usr/bin/git', '-C', str(root), 'diff', '--quiet', 'HEAD', '--'], env=env, check=True)
    return sha


def committed_tree(root, state, sha):
    # Build exactly the committed tree: ignored go.work/vendor and untracked Go
    # files in the caller's checkout must never acquire a false HEAD stamp.
    sources = private_directory(state/'sources')
    source = Path(tempfile.mkdtemp(prefix=sha+'-', dir=sources))
    archive = source/'committed-source.tar'
    run_command(['/usr/bin/git', '-C', str(root), 'archive', '--format=tar',
                    '--output', str(archive), sha], check=True)
    tree = private_directory(source/'tree')
    with tarfile.open(archive) as committed:
        members = committed.getmembers()
        links = []
        for member in members:
            destination = tree/member.name
            if (not destination.resolve().is_relative_to(tree) or
                    not (member.isfile() or member.isdir() or member.issym())):
                raise ValueError('Unsafe committed source archive member: '+member.name)
            if member.issym():
                target = Path(member.linkname)
                if target.is_absolute() or not (destination.parent/target).resolve().is_relative_to(tree):
                    raise ValueError('Unsafe committed source symlink: '+member.name)
                links.append((destination, target))
        # Materialize committed files first; symlinks cannot redirect extraction.
        options = {"filter": "fully_trusted"} if sys.version_info >= (3, 12) else {}
        committed.extractall(tree, members=[m for m in members if not m.issym()], **options)
        for destination, target in links:
            destination.symlink_to(target)
        for destination, _ in links:
            try:
                resolved = destination.resolve(strict=True)
            except FileNotFoundError:
                resolved = destination.resolve(strict=False)
            except (OSError, RuntimeError) as error:
                raise ValueError('Invalid committed source symlink chain: '+str(destination)) from error
            if not resolved.is_relative_to(tree):
                raise ValueError('Committed source symlink escapes tree: '+str(destination))
    return tree


def build_binary(root, state, sha, go):
    output = state/'binaries'/sha/'claude-notifications'
    private_directory(output.parent)
    if output.is_file():
        return output
    compiler = shutil.which(go)
    if not compiler:
        raise ValueError('Go is required unless --binary supplies an exact-source build')
    env = {'PATH': '/usr/bin:/bin', 'GOMAXPROCS': '2', 'GOTELEMETRY': 'off', 'GOWORK': 'off'}
    for key, leaf in (('HOME','build-home'),('GOCACHE','go-cache'),('GOMODCACHE','go-modules'),('TMPDIR','build-tmp')):
        env[key] = str(private_directory(state/leaf))
    tree = committed_tree(root, state, sha)
    fd, temporary = tempfile.mkstemp(prefix='build-', dir=output.parent)
    os.close(fd)
    try:
        detail('Building clean source '+sha+' (private reusable Go cache)...')
        run_command([compiler, 'build', '-mod=readonly', '-ldflags', '-s -w -X main.selectorSourceCommit='+sha,
                        '-o', temporary, './cmd/claude-notifications'], cwd=tree, env=env, check=True)
        source_identity(root, sha)
        os.replace(temporary, output)
    finally:
        Path(temporary).unlink(missing_ok=True)
    return output


def native_archive(state, supplied):
    if supplied:
        return supplied.resolve(strict=True)
    gh = shutil.which('gh')
    if not gh:
        raise ValueError('Provide --native-zip or install/authenticate GitHub CLI (gh)')
    release = json.loads(command_output([gh, 'release', 'view', '--repo', REPO,
                                                 '--json', 'tagName'], text=True))['tagName']
    if not re.fullmatch(r'v[0-9]+\.[0-9]+\.[0-9]+', release):
        raise ValueError('Unexpected public release tag')
    cache = private_directory(state/'native'/release)
    archive, manifest = cache/'ClaudeNotifier.app.zip', cache/'checksums.txt'
    if not archive.exists() or not manifest.exists():
        run_command([gh, 'release', 'download', release, '--repo', REPO, '--dir', str(cache),
                        '--pattern', 'ClaudeNotifier.app.zip', '--pattern', 'checksums.txt', '--clobber'], check=True)
    matches = [line.split()[0] for line in manifest.read_text().splitlines()
               if len(line.split()) == 2 and line.split()[1] == 'ClaudeNotifier.app.zip']
    if matches != [digest(archive)]:
        raise ValueError('Public native archive checksum mismatch')
    return archive


def build_portable(root, state, sha, go, binary, version, arch):
    # The official builder embeds the committed skills/manifest and supplied
    # exact-source executable; no hand-written substitute package is accepted.
    output = state/'portable'/sha/('agent-notify-portable-darwin-'+arch+'.zip')
    private_directory(output.parent)
    proof = output.with_suffix('.json')
    expected = {'SourceCommit': sha, 'BinarySHA256': digest(binary)}
    if output.is_file() and proof.is_file():
        cached = json.loads(proof.read_text())
        if cached == dict(expected, ArchiveSHA256=digest(output)):
            return output
    compiler = shutil.which(go)
    if not compiler:
        raise ValueError('Go is required to build the real portable package')
    tree = committed_tree(root, state, sha)
    env = {'PATH': '/usr/bin:/bin', 'GOMAXPROCS': '2', 'GOTELEMETRY': 'off', 'GOWORK': 'off'}
    for key, leaf in (('HOME','build-home'),('GOCACHE','go-cache'),('GOMODCACHE','go-modules'),('TMPDIR','build-tmp')):
        env[key] = str(private_directory(state/leaf))
    run_command([compiler,'run','-mod=readonly','./cmd/build-portable-package',
                    '-version',version[1:],'-os','darwin','-arch',arch,
                    '-executable',str(binary),'-output',str(output),
                    '-workdir',str(output.parent/'expanded')], cwd=tree, env=env,check=True)
    source_identity(root,sha)
    proof.write_text(json.dumps(dict(expected, ArchiveSHA256=digest(output))))
    return output


def build_optional_utilities(root, state, sha, go, arch):
    if arch not in ('arm64','amd64'):
        raise ValueError('Unsupported macOS utility architecture')
    source_identity(root,sha)
    utilities = private_directory(state/'utilities')
    source_cache = private_directory(utilities/sha)
    cache = private_directory(source_cache/arch)
    if not cache.is_relative_to(state.resolve()):
        raise ValueError('TEST utility cache escapes private state')
    outputs = {name: cache/(name+'-darwin-'+arch)
               for name in ('sound-preview','list-devices','list-sounds')}
    proof = cache/'source-proof.json'
    expected = {'SourceCommit': sha, 'OS': 'darwin', 'Arch': arch}
    paths = [*outputs.values(), proof]
    if any(path.is_symlink() for path in paths):
        raise ValueError('TEST utility cache must not contain symlinks')
    if all(path.is_file() for path in paths):
        for path in paths:
            identity = path.stat()
            if identity.st_uid != os.getuid() or stat.S_IMODE(identity.st_mode) & 0o077:
                raise ValueError('TEST utility cache must be private: '+str(path))
        cached = json.loads(proof.read_text())
        hashes = {path.name: digest(path) for path in outputs.values()}
        if cached == dict(expected, SHA256=hashes):
            source_identity(root,sha)
            return outputs
    compiler = shutil.which(go)
    if not compiler:
        raise ValueError('Go is required to build the real optional utilities')
    tree = committed_tree(root,state,sha)
    env = {'PATH':'/usr/bin:/bin','GOMAXPROCS':'2','GOTELEMETRY':'off',
           'GOWORK':'off','GOOS':'darwin','GOARCH':arch}
    for key,leaf in (('HOME','build-home'),('GOCACHE','go-cache'),('GOMODCACHE','go-modules'),('TMPDIR','build-tmp')):
        env[key] = str(private_directory(state/leaf))
    detail('Building clean-source optional utilities '+sha+'...')
    for name,output in outputs.items():
        fd,temporary = tempfile.mkstemp(prefix='build-',dir=cache)
        os.close(fd)
        try:
            run_command([compiler,'build','-mod=readonly','-o',temporary,'./cmd/'+name],
                           cwd=tree,env=env,check=True)
            source_identity(root,sha)
            Path(temporary).chmod(0o700)
            os.replace(temporary,output)
        finally:
            Path(temporary).unlink(missing_ok=True)
    proof.write_text(json.dumps(dict(expected,SHA256={path.name:digest(path) for path in outputs.values()})))
    proof.chmod(0o600)
    return outputs


def discover_clis(args):
    result = {}
    for name in ('claude','codex','opencode','gemini','qoder'):
        found = str(args.gemini_cli) if name == 'gemini' and args.gemini_cli else shutil.which(name)
        if name == 'qoder':
            found = str(args.qoder_cli) if getattr(args, 'qoder_cli', None) else found or shutil.which('qodercli')
        if found:
            path = Path(found).resolve(strict=True)
            if not path.is_file() or not os.access(path,os.X_OK):
                raise ValueError('CLI must be an actual executable: '+str(path))
            result[name] = str(path)
    return result


def private_cache_leaf(path, executable=False):
    try:
        identity = path.lstat()
    except FileNotFoundError:
        return False
    check_private_cache_identity(path, identity, executable)
    return True


def check_private_cache_identity(path, identity, executable=False):
    mode = stat.S_IMODE(identity.st_mode)
    if (not stat.S_ISREG(identity.st_mode) or identity.st_uid != os.getuid() or
            mode & 0o077 or (executable and not mode & 0o100) or
            (not executable and mode != 0o600)):
        raise ValueError('Unsafe private Claude cache file: '+str(path))


def private_cache_bytes(path, executable=False):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(fd, 'rb') as stream:
        check_private_cache_identity(path, os.fstat(stream.fileno()), executable)
        return stream.read()


def write_private_cache_proof(path, proof):
    # Revalidate both private cache ancestors before unsandboxed metadata writes.
    for parent in (path.parent.parent, path.parent):
        identity = parent.lstat()
        if (not stat.S_ISDIR(identity.st_mode) or identity.st_uid != os.getuid() or
                stat.S_IMODE(identity.st_mode) != 0o700):
            raise ValueError('Unsafe private Claude cache directory: '+str(parent))
    private_cache_leaf(path)
    fd, temporary = tempfile.mkstemp(prefix='proof-',dir=path.parent)
    try:
        with os.fdopen(fd, 'w') as stream:
            os.fchmod(stream.fileno(),0o600)
            json.dump(proof,stream)
        private_cache_leaf(path)
        os.replace(temporary,path)  # Replaces the leaf itself; never follows it.
    finally:
        Path(temporary).unlink(missing_ok=True)


def stage_claude_cli(installed):
    """Retain signed installed Claude bytes locally to avoid external-volume dyld stalls."""
    source = Path(installed['claude']) if 'claude' in installed else None
    if source is None:
        return {}
    with source.open('rb') as executable:
        magic = executable.read(4)
    if magic not in (b'\xcf\xfa\xed\xfe', b'\xfe\xed\xfa\xcf',
                     b'\xca\xfe\xba\xbe', b'\xbe\xba\xfe\xca',
                     b'\xca\xfe\xba\xbf', b'\xbf\xba\xfe\xca'):
        return {}  # Script/npm installations require their original directory layout.
    checksum = digest(source)
    # Keep this cache on the system's local temporary disk even when --state-dir
    # deliberately places the installer/native TEST profile on an external disk.
    cache = private_directory(Path('/private/tmp')/('agent-notifications-cli-preview-TEST-'+str(os.getuid())))
    directory = private_directory(cache/checksum)
    snapshot = directory/'claude'
    path = directory/'proof.json'
    snapshot_exists = private_cache_leaf(snapshot,executable=True)
    proof_exists = private_cache_leaf(path)
    if not snapshot_exists or hashlib.sha256(private_cache_bytes(snapshot,executable=True)).hexdigest() != checksum:
        fd, temporary = tempfile.mkstemp(prefix='claude-',dir=directory)
        try:
            with os.fdopen(fd,'wb') as output, source.open('rb') as original:
                shutil.copyfileobj(original,output)
                os.fchmod(output.fileno(),0o700)
            if digest(Path(temporary)) != checksum:
                raise ValueError('Installed Claude changed while creating its TEST snapshot')
            private_cache_leaf(snapshot,executable=True)
            os.replace(temporary,snapshot)
        finally:
            Path(temporary).unlink(missing_ok=True)
    run_command(['/usr/bin/codesign','--verify','--strict',str(snapshot)],
                   check=True,capture_output=True,timeout=20)
    if digest(source) != checksum:
        raise ValueError('Installed Claude changed during TEST snapshot verification')
    proof = {'original':str(source),'execution':str(snapshot),
             'original_sha256':checksum,'snapshot_sha256':hashlib.sha256(private_cache_bytes(snapshot,executable=True)).hexdigest(),
             'codesign':'verified-strict','original_device':source.stat().st_dev,
             'snapshot_device':snapshot.stat().st_dev}
    if proof_exists:
        cached = json.loads(private_cache_bytes(path))
        if all(cached.get(key) == value for key,value in proof.items()) and 'actual_version' in cached:
            proof['actual_version'] = cached['actual_version']
    write_private_cache_proof(path,proof)
    return {'claude':dict(proof,proof_path=str(path))}


def local_git_snapshot(root, lab, sha, env):
    snapshot = lab/'source.git'
    git_env = {'PATH':'/usr/bin:/bin','HOME':env['HOME'],
               'GIT_CONFIG_NOSYSTEM':'1','GIT_CONFIG_GLOBAL':'/dev/null',
               'GIT_CONFIG_SYSTEM':'/dev/null','GIT_TERMINAL_PROMPT':'0'}
    run_command(['/usr/bin/git','-c','init.defaultBranch=main','init','--quiet','--bare',str(snapshot)],env=git_env,check=True,stdout=subprocess.DEVNULL)
    run_command(['/usr/bin/git','-C',str(snapshot),'-c','protocol.file.allow=always',
                    'fetch','--quiet','--depth=1',str(root),sha],env=git_env,check=True)
    for ref in ('refs/tags/dist/platform-source/'+sha,'refs/heads/release/platform-macos'):
        run_command(['/usr/bin/git','-C',str(snapshot),'update-ref',ref,sha],env=git_env,check=True)
    run_command(['/usr/bin/git','-C',str(snapshot),'symbolic-ref','HEAD','refs/heads/release/platform-macos'],env=git_env,check=True)
    config = lab/'gitconfig'
    urls = ('https://github.com/'+REPO+'.git','https://github.com/'+REPO,
            'git@github.com:'+REPO+'.git','git@github.com:'+REPO,
            'ssh://git@github.com/'+REPO+'.git','ssh://git@github.com/'+REPO)
    config.write_text('[protocol]\n\tallow = never\n[protocol "file"]\n\tallow = always\n'
                      '[credential]\n\thelper =\n[core]\n\thooksPath = /dev/null\n'+
                      '[url "'+snapshot.as_uri()+'"]\n'+''.join('\tinsteadOf = '+url+'\n' for url in urls))
    env.update(GIT_CONFIG_GLOBAL=str(config),GIT_CONFIG_SYSTEM='/dev/null',
               GIT_CONFIG_NOSYSTEM='1',GIT_TERMINAL_PROMPT='0',GIT_ASKPASS='/usr/bin/false',
               SSH_ASKPASS='/usr/bin/false')


def host_credential_paths(home=None):
    home = Path.home() if home is None else home
    blocked = [home/leaf for leaf in ('.claude','.claude.json','.codex','.gemini','.qoder','.qodercli','.config',
                                    '.gitconfig','.git-credentials','.ssh','.aws','.npmrc','.local/share/opencode',
                                    'Library/Keychains','Library/Application Support/Claude',
                                    'Library/Application Support/Codex')]
    blocked.append(Path('/Library/Keychains'))
    # Cover the spelling a CLI may open and the actual target of host symlinks.
    return sorted({str(path) for entry in blocked for path in (entry, entry.resolve())})


def validate_test_state(path):
    resolved = path.resolve()
    if any(resolved.is_relative_to(Path(blocked)) for blocked in host_credential_paths()):
        raise ValueError('TEST state must be outside credential-denied host directories: '+str(path))
    return path


def cli_proxies(commands, lab, installed, env, sha, snapshots=None, diagnostics=None, helper_identity=None):
    if not Path('/usr/bin/sandbox-exec').is_file():
        raise ValueError('Real CLI preview requires macOS sandbox-exec')
    blocked = host_credential_paths()
    profile = lab/'cli.sb'
    quoted = lambda value: json.dumps(str(value))
    profile.write_text('(version 1)\n(allow default)\n(deny network*)\n'
                       '(deny process-exec (literal "/usr/bin/security"))\n'
                       '(deny mach-lookup (global-name "com.apple.securityd") '
                       '(global-name "com.apple.securityd.xpc") (global-name "com.apple.KeychainCircleNotification") '
                       '(global-name-regex #".*(securityd|SecurityAgent|keychain).*"))\n'
                       '(deny file-write* (require-all (require-not (subpath '+quoted(lab)+')) '
                       '(require-not (literal "/dev/null"))))\n'+
                       ''.join('(deny file-read* file-write* (subpath '+quoted(p)+'))\n' for p in blocked))
    # Empty Gemini system/user inputs prevent upward .env/settings/trust search.
    for directory in (lab,Path(env['HOME']),Path(env['GEMINI_CLI_HOME']),Path(env['HOME'])/'.gemini'):
        private_directory(directory)
        (directory/'.env').write_text('')
    for key,leaf in (('GEMINI_CLI_SYSTEM_SETTINGS_PATH','gemini-system.json'),
                     ('GEMINI_CLI_SYSTEM_DEFAULTS_PATH','gemini-defaults.json'),
                     ('GEMINI_CLI_TRUSTED_FOLDERS_PATH','gemini-trust.json')):
        path = lab/leaf
        path.write_text('{}\n')
        env[key] = str(path)
    env.update(DISABLE_AUTOUPDATER='1',CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1',
               DISABLE_TELEMETRY='1',DO_NOT_TRACK='1',OTEL_SDK_DISABLED='true',
               GEMINI_TELEMETRY_ENABLED='false',OPENCODE_DISABLE_AUTOUPDATE='1')
    snapshots = snapshots or {}
    execution = {name:snapshots[name]['execution'] if name in snapshots else path
                 for name,path in installed.items()}
    diagnostics = private_directory(diagnostics or lab)
    identities = {name: {'original_sha256': digest(Path(installed[name])),
                         'execution_sha256': digest(Path(execution[name]))} for name in installed}
    data = {'lab':str(lab),'diagnostics':str(diagnostics),'installed':installed,'execution':execution,'snapshots':snapshots,'identities':identities,
            'env':env,'profile':str(profile),
            'sha':sha,'repo':REPO,'helper_identity':helper_identity or {}}
    settings = lab/'cli-proxy.json'
    settings.write_text(json.dumps(data))
    code = r'''import hashlib, json, os, pathlib, re, select, signal, stat, subprocess, sys, tempfile, time
D = json.loads(pathlib.Path(SETTINGS).read_text())
def private_cache_leaf(path, executable=False):
    try:
        identity = path.lstat()
    except FileNotFoundError:
        return False
    check_private_cache_identity(path, identity, executable)
    return True


def check_private_cache_identity(path, identity, executable=False):
    mode = stat.S_IMODE(identity.st_mode)
    if (not stat.S_ISREG(identity.st_mode) or identity.st_uid != os.getuid() or
            mode & 0o077 or (executable and not mode & 0o100) or
            (not executable and mode != 0o600)):
        raise ValueError('Unsafe private Claude cache file: '+str(path))


def private_cache_bytes(path, executable=False):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(fd, 'rb') as stream:
        check_private_cache_identity(path, os.fstat(stream.fileno()), executable)
        return stream.read()


def write_private_cache_proof(path, proof):
    # Revalidate both private cache ancestors before unsandboxed metadata writes.
    for parent in (path.parent.parent, path.parent):
        identity = parent.lstat()
        if (not stat.S_ISDIR(identity.st_mode) or identity.st_uid != os.getuid() or
                stat.S_IMODE(identity.st_mode) != 0o700):
            raise ValueError('Unsafe private Claude cache directory: '+str(parent))
    private_cache_leaf(path)
    fd, temporary = tempfile.mkstemp(prefix='proof-',dir=path.parent)
    try:
        with os.fdopen(fd, 'w') as stream:
            os.fchmod(stream.fileno(),0o600)
            json.dump(proof,stream)
        private_cache_leaf(path)
        os.replace(temporary,path)  # Replaces the leaf itself; never follows it.
    finally:
        pathlib.Path(temporary).unlink(missing_ok=True)


lab = pathlib.Path(D['lab'])
diagnostics = pathlib.Path(D['diagnostics'])
def private_file(path, flags):
    descriptor = os.open(path, flags | os.O_NOFOLLOW, 0o600)
    identity = os.fstat(descriptor)
    if (not stat.S_ISREG(identity.st_mode) or identity.st_uid != os.getuid() or
            stat.S_IMODE(identity.st_mode) != 0o600):
        os.close(descriptor)
        raise ValueError('Unsafe TEST diagnostic file: '+str(path))
    return os.fdopen(descriptor, 'ab', buffering=0)
def receipt(value):
    with private_file(diagnostics/'cli-commands.jsonl', os.O_WRONLY | os.O_CREAT | os.O_APPEND) as log:
        log.write((json.dumps(value)+'\n').encode())
name = pathlib.Path(sys.argv[0]).name
args = sys.argv[1:]
def local(value):
    p = pathlib.Path(value)
    return p.is_absolute() and p.resolve().is_relative_to(lab)
def marketplace(value):
    if not local(value): return False
    root = pathlib.Path(value)
    path = root/'.agents/plugins/marketplace.json'
    try:
        doc = json.loads(path.read_text())
        expected = 'agentplugins-'+hashlib.sha256(root.name.encode()).hexdigest()[:12]
        if doc.get('name') != expected: return False
        if [p.get('name') for p in doc.get('plugins',[])] != ['agent-notify']: return False
        if doc['plugins'][0].get('source') != {'source':'local','path':'./'}: return False
        known.add(expected)
        registry.write_text(json.dumps(sorted(known)))
        return True
    except (OSError,ValueError,KeyError): return False
registry = lab/'allowed-codex-marketplaces.json'
known = set(json.loads(registry.read_text())) if registry.exists() else set()
allowed = args == ['--version']
if name == 'claude':
    exact = 'claude-notifications-go@claude-notifications-go'
    allowed |= args in [['plugin','list','--json'],['plugin','marketplace','list','--json']]
    # UAP's MCP health check for the installed plugin server.
    allowed |= args == ['mcp','get','plugin:agent-notify:agent-notifications']
    allowed |= args in [['plugin',verb,exact] for verb in ('install','update','uninstall')]
    check = args
    if len(check) > 2 and check[0] == '--settings' and local(check[1]): check = check[2:]
    sources = [D['repo']+'#'+ref for ref in ('dist/platform-source/'+D['sha'],'release/platform-macos')]
    allowed |= check in [['plugin','marketplace','add',source] for source in sources]
if name == 'codex':
    allowed |= args == ['plugin','list','--json']
    # Setup asks Codex itself to trust the hooks it registers (hooks/list + config/batchWrite).
    allowed |= args == ['app-server']
    # UAP scopes its read-only listing to the managed marketplace, possibly
    # before this profile has registered it, so check only the name shape.
    allowed |= (len(args) == 5 and args[:3] == ['plugin','list','--marketplace'] and args[4] == '--json' and
                re.fullmatch(r'agentplugins-[0-9a-f]{12}', args[3]) is not None)
    if len(args) == 5 and args[:3] == ['plugin','marketplace','add'] and args[4] == '--json':
        allowed |= marketplace(args[3])
    allowed |= args in [['plugin','marketplace',verb,key,'--json'] for verb in ('update','remove') for key in known]
    allowed |= args in [['plugin',verb,'agent-notify@'+key,'--json'] for verb in ('add','remove') for key in known]
if name == 'qoder' and len(args) == 8:
    allowed |= (args[0] == '--config-dir' and local(args[1]) and
                args[2:4] == ['plugins','install'] and local(args[4]) and
                args[5:] == ['--scope','user','--json'])
if name == 'qoder' and len(args) == 9:
    allowed |= (args[0] == '--config-dir' and local(args[1]) and
                args[2:] == ['plugins','uninstall','agent-notifications-qoder@local','--scope','user','--json','--keep-data'])
if not allowed or name not in D['installed']:
    receipt({'cli':name,'args':args,'rejected':True,'exit_code':99})
    print('Rejected TEST CLI command: '+name+' '+repr(args),file=sys.stderr)
    sys.exit(99)
# SDK native adapters intentionally filter ambient environment. Restore only
# this harness's fixed private environment, preserving their private profile.
env = dict(D['env'])
for key in ('HOME','CODEX_HOME','CLAUDE_CONFIG_DIR','GEMINI_CLI_HOME','QODER_CONFIG_DIR','TMPDIR'):
    if key in os.environ:
        if not local(os.environ[key]): sys.exit('Rejected non-TEST CLI profile')
        env[key] = os.environ[key]
started = time.monotonic_ns()
command_id = str(started)+'-'+str(os.getpid())
phase = 'version' if args == ['--version'] else ('list' if 'list' in args else 'registration')
base = {'command_id':command_id,'cli':name,'executable':D['installed'][name],
        'execution':D['execution'][name],'args':args,'phase':phase,
        'source_commit':D['sha'],'identity':D['identities'][name],'helper_identity':D['helper_identity'],
        'monotonic_start_ns':started}
receipt(dict(base,event='start',proxy_pid=os.getpid()))
interrupted = 0
def interrupt(signum, frame):
    global interrupted
    interrupted = signum
for signum in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
    signal.signal(signum, interrupt)
process = None
captures = []
output_paths = {}
timed_out = False
cleanup_forced = False
exit_code = None
version = bytearray()
version_error = bytearray()
failure = None
try:
    if name in D['snapshots']:
        snapshot = D['snapshots'][name]
        private_cache_leaf(pathlib.Path(snapshot['execution']),executable=True)
        private_cache_leaf(pathlib.Path(snapshot['proof_path']))
    for label in ('stdout','stderr'):
        path = diagnostics/(command_id+'-'+label+'.log')
        captures.append(private_file(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL))
        output_paths[label] = str(path)
    # A private group inside the inherited SDK session keeps its containment
    # contract while allowing the proxy to join its own children on cancellation.
    process = subprocess.Popen(['/usr/bin/sandbox-exec','-f',D['profile'],D['execution'][name]]+args,
                               cwd=lab,env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE,
                               preexec_fn=os.setpgrp)
    receipt(dict(base,event='spawn',child_pid=process.pid,output_paths=output_paths))
    pipes = {process.stdout:0, process.stderr:1}
    sizes = [0,0]
    truncated = [False,False]
    deadline = time.monotonic()+60
    cleanup_deadline = None
    while pipes or process.poll() is None:
        now = time.monotonic()
        if cleanup_deadline is None and (interrupted or now >= deadline):
            timed_out = not bool(interrupted)
            try: os.killpg(process.pid,signal.SIGTERM)
            except ProcessLookupError: pass
            cleanup_deadline = now+2
        if cleanup_deadline is not None and now >= cleanup_deadline:
            try:
                os.killpg(process.pid,signal.SIGKILL)
                cleanup_forced = True
            except ProcessLookupError: pass
            # A child escaping its private group remains the SDK session's
            # responsibility; never wait forever on its inherited pipe.
            for pipe in pipes: pipe.close()
            pipes.clear()
            break
        readable, _, _ = select.select(list(pipes),[],[],.05)
        for pipe in readable:
            data = os.read(pipe.fileno(),65536)
            index = pipes[pipe]
            if not data:
                pipe.close()
                del pipes[pipe]
                continue
            retained = data[:max(0,1048576-sizes[index])]
            captures[index].write(retained)
            sizes[index] += len(retained)
            if len(retained) < len(data) and not truncated[index]:
                captures[index].write(b'\n[TEST diagnostic output truncated at 1048576 bytes]\n')
                truncated[index] = True
            if args == ['--version']:
                retained_version = version if index == 0 else version_error
                retained_version.extend(data[:max(0,8192-len(retained_version))])
            if args != ['--version'] or index == 0:
                try: os.write(1+index,data)
                except BrokenPipeError:
                    interrupted = signal.SIGTERM
    exit_code = process.wait(timeout=2)
    if args == ['--version'] and exit_code and version_error:
        sys.stderr.buffer.write(version_error)
    if args == ['--version'] and not exit_code and not interrupted and not timed_out and name in D['snapshots']:
        snapshot = D['snapshots'][name]
        proof = {key:value for key,value in snapshot.items() if key != 'proof_path'}
        proof['actual_version'] = version.decode(errors='replace').strip()
        write_private_cache_proof(pathlib.Path(snapshot['proof_path']),proof)
except BaseException as error:
    failure = type(error).__name__
    raise
finally:
    if process is not None and (interrupted or timed_out or failure):
        if not cleanup_forced:
            try: os.killpg(process.pid,signal.SIGKILL)
            except ProcessLookupError: pass
        if process.poll() is None:
            process.wait(timeout=2)
        exit_code = process.returncode
    for capture in captures: capture.close()
    ended = time.monotonic_ns()
    receipt(dict(base,event='finish',monotonic_end_ns=ended,duration_ms=(ended-started)/1000000,
                 exit_code=exit_code,timeout=timed_out,cancelled=bool(interrupted),signal=interrupted,
                 cleanup_forced=cleanup_forced,output_paths=output_paths,error=failure))
if interrupted: sys.exit(128+interrupted)
if timed_out: sys.exit('TEST CLI command exceeded 60 seconds')
sys.exit(exit_code)
'''.replace('SETTINGS',repr(str(settings)))
    for name in installed:
        path = commands/name
        path.write_text('#!'+str(Path(sys.executable).resolve())+' -I\n'+code)
        path.chmod(0o700)


def offline_transport(commands, assets, root, sha, version, name, requests):
    raw = 'https://raw.githubusercontent.com/'+REPO+'/'+sha
    mapping = {raw+'/bin/'+leaf: root/'bin'/leaf
               for leaf in ('setup.sh','bootstrap.sh','release-channel.sh','install.sh')}
    mapping[raw+'/release-channels.tsv'] = assets/'channels.tsv'
    mapping['https://github.com/'+REPO+'/archive/'+sha+'.tar.gz'] = assets/'source.tar.gz'
    base = 'https://preview-installer.invalid/releases/download/'+version+'/'
    mapping.update({base+leaf: assets/leaf for leaf in ('checksums.txt',name,'ClaudeNotifier.app.zip','agent-notify-portable-darwin-'+('arm64' if os.uname().machine == 'arm64' else 'amd64')+'.zip')})
    arch = 'arm64' if os.uname().machine == 'arm64' else 'amd64'
    mapping.update({base+utility+'-darwin-'+arch: assets/(utility+'-darwin-'+arch)
                    for utility in ('sound-preview','list-devices','list-sounds')})
    # Copy source inputs so every acquisition sees the verified source snapshot.
    for url, source in list(mapping.items()):
        if source.is_relative_to(root):
            destination = assets/source.name
            shutil.copyfile(source, destination)
            mapping[url] = destination
    clauses = '\n'.join(' '+shlex.quote(url)+') source='+shlex.quote(str(file))+' ;;'
                        for url,file in mapping.items())
    script = '''#!/bin/bash
set -eu
out=""; url=""; accept=""
while [ "$#" -gt 0 ]; do
 case "$1" in
  -o|-H|--connect-timeout|--max-time)
   [ "$#" -ge 2 ] || exit 99
   case "$1" in -o) out=$2 ;; -H) accept=$2 ;; esac
   shift 2 ;;
  -fsSL|-fSL|-sS|-s|-f|-L) shift ;;
  -*) echo "Unsupported TEST curl option: $1" >&2; exit 99 ;;
  *) [ -z "$url" ] || exit 99; url=$1; shift ;;
 esac
done
printf '%s\\n' "$url" >> REQUESTS
case "$url" in
 API_MAIN|API_TAG)
  [ "$accept" = 'Accept: application/vnd.github.sha' ] && [ -n "$out" ] || exit 99
  printf '%s' COMMIT > "$out"; exit 0 ;;
 CLAUSES
 *) echo "Unexpected TEST download: $url" >&2; exit 99 ;;
esac
if [ -n "$out" ]; then cp "$source" "$out"; else cat "$source"; fi
'''.replace('REQUESTS', shlex.quote(str(requests))).replace('API_MAIN', shlex.quote('https://api.github.com/repos/'+REPO+'/commits/main')).replace('API_TAG', shlex.quote('https://api.github.com/repos/'+REPO+'/commits/'+version)).replace('COMMIT', shlex.quote(sha)).replace('CLAUSES', clauses)
    (commands/'curl').write_text(script)
    for path in commands.iterdir():
        path.chmod(0o700)


def preview(args):
    if sys.platform != 'darwin' or not os.isatty(0) or not os.isatty(1):
        raise ValueError('This macOS preview requires an interactive terminal')
    root = Path(__file__).resolve().parent.parent
    state = private_directory(validate_test_state(args.state_dir or Path(tempfile.gettempdir())/('agent-notifications-preview-TEST-'+str(os.getuid()))))
    if state.is_relative_to(root):
        raise ValueError('Keep TEST state outside the source checkout')
    lab = Path(tempfile.mkdtemp(prefix='AllAgents-TEST-',dir=state))
    log_path = lab/'preparation.log'
    diagnostics = None
    status = 1
    try:
        diagnostics = private_directory(private_directory(Path.home()/'.agent-notifications-preview-TEST')/lab.name)
        with Preparation(log_path, plain=args.plain) as preparation:
            sha = source_identity(root)
            detail('Retained TEST profile: '+str(lab))
            detail('Private reusable TEST cache: '+str(state))
            preparation.stage('Preparing preview executable')
            binary = args.binary.resolve(strict=True) if args.binary else build_binary(root,state,sha,args.go)
            detail('Preview executable: '+str(binary))
            preparation.stage('Preparing signed desktop helper')
            archive = native_archive(state,args.native_zip)
            detail('Signed desktop helper archive: '+str(archive))
            installed = discover_clis(args)
            commands = private_directory(lab/'fixture-tools')
            trusted = private_directory(lab/'trusted-tools')
            assets = private_directory(lab/'assets')
            preparation.stage('Creating isolated preview inputs')
            env = {key:os.environ[key] for key in ('TERM','COLORTERM','TERM_PROGRAM','NO_COLOR','LANG','LC_CTYPE') if key in os.environ}
            if os.environ.get('BOOTSTRAP_VERBOSE') == '1':
                env['BOOTSTRAP_VERBOSE'] = '1'
            env['PATH'] = str(commands)+os.pathsep+str(trusted)
            for tool in TOOLS:
                source = shutil.which(tool)
                if source:
                    (trusted/tool).symlink_to(source)
            for key in PRIVATE_KEYS:
                env[key] = str(private_directory(lab/key))
            arch = 'arm64' if os.uname().machine == 'arm64' else 'amd64'
            name = 'claude-notifications-darwin-'+arch
            staged = assets/name
            shutil.copyfile(binary,staged)
            staged.chmod(0o700)
            version = command_output([str(staged),'--version'],env=env,text=True).strip().split()[-1]
            if not re.fullmatch(r'v[0-9]+\.[0-9]+\.[0-9]+',version):
                raise ValueError('Unexpected candidate binary version')
            shutil.copyfile(archive,assets/'ClaudeNotifier.app.zip')
            preparation.stage('Preparing portable package')
            portable = build_portable(root, state, sha, args.go, staged, version, arch)
            detail('Portable package cache: '+str(portable))
            shutil.copyfile(portable, assets/portable.name)
            preparation.stage('Preparing sound and device utilities')
            utilities = build_optional_utilities(root,state,sha,args.go,arch)
            detail('Optional utility cache: '+json.dumps({name:str(path) for name,path in utilities.items()}))
            for utility in utilities.values():
                shutil.copyfile(utility,assets/utility.name)
                (assets/utility.name).chmod(0o700)
            run_command(['/usr/bin/git','-C',str(root),'archive','--format=tar.gz',
                            '--prefix=agent-notifications-'+sha+'/', '--output',str(assets/'source.tar.gz'),sha],check=True)
            (assets/'checksums.txt').write_text(''.join(digest(assets/leaf)+'  '+leaf+'\n' for leaf in (name,'ClaudeNotifier.app.zip',portable.name,*(path.name for path in utilities.values()))))
            rows = ['# agent-notifications-platform-channels-v1']
            for platform, cpu in (('darwin','amd64'),('darwin','arm64'),('linux','amd64'),('linux','arm64'),('windows','amd64')):
                ref = 'release/platform-macos' if platform == 'darwin' else 'release/platform-linux-windows'
                rows.append('\t'.join([platform,cpu,version,sha,sha,ref]))
            (assets/'channels.tsv').write_text('\n'.join(rows)+'\n')
            preparation.stage('Preparing offline CLI registration')
            offline_transport(commands,assets,root,sha,version,name,lab/'acquisitions.log')
            local_git_snapshot(root, lab, sha, env)
            snapshots = stage_claude_cli(installed)
            env['BOOTSTRAP_DIAGNOSTIC_ROOT'] = str(diagnostics)
            cli_proxies(commands, lab, installed, env, sha, snapshots, diagnostics,
                        {'SourceCommit':sha,'SHA256':digest(staged)})
            env['BOOTSTRAP_RELEASES_BASE_URL'] = 'https://preview-installer.invalid/releases'
            # Supported read-only intent verifies the executable, not its filename/cache key.
            preparation.stage('Verifying preview provenance')
            intent = assets/'source-proof.json'
            result = run_command([str(staged),'setup-products','prepare','--products','opencode',
                                     '--intent-file',str(intent),'--plain'],cwd=lab,env=env,
                                    text=True,capture_output=True,timeout=40)
            if result.returncode or result.stdout != 'prepared\n':
                raise ValueError('Read-only source verification failed: '+result.stdout+result.stderr)
            proof = json.loads(intent.read_text())['provenance']
            if proof['SourceCommit'] != sha or proof['SHA256'] != digest(staged):
                raise ValueError('Binary SourceCommit/SHA256 does not match clean repository HEAD')
            source_identity(root,sha)
            if getattr(args, 'existing_config', False):
                preparation.stage('Preparing existing TEST notification settings')
                run_command([str(staged),'config','init','--json'],cwd=lab,env=env,
                            text=True,capture_output=True,check=True)
            detail('Actual installed CLIs (missing CLIs remain absent): '+json.dumps(installed))
            for name, snapshot in snapshots.items():
                detail(name+' TEST execution snapshot: '+snapshot['execution']+' (SHA256 '+snapshot['snapshot_sha256']+')')
            detail('CLI registration uses a local source snapshot; CLI network and host credentials are denied.')
            detail('This previews installation only; it does not run agents or verify notification delivery.')
        command = [str(trusted/'bash'),str(assets/'setup.sh')]+(['--plain'] if args.plain else ['--ui','auto'])
        status = subprocess.run(command,cwd=lab,env=env).returncode
        return status
    except KeyboardInterrupt:
        print('\nPreview cancelled.', file=sys.stderr, flush=True)
        return 130
    except (ValueError,OSError,subprocess.SubprocessError) as error:
        if isinstance(error, subprocess.CalledProcessError):
            message = Path(error.cmd[0]).name+' exited with status '+str(error.returncode)+'; see preparation log'
        elif isinstance(error, subprocess.TimeoutExpired):
            message = Path(error.cmd[0]).name+' timed out; see preparation log'
        else:
            message = str(error)
        print('Preview failed: '+message, file=sys.stderr, flush=True)
        return 1
    finally:
        print('\nTEST profile retained (keep while native app is registered): '+str(lab), flush=True)
        if status != 0 or os.environ.get('BOOTSTRAP_VERBOSE') == '1':
            print('Preparation log: '+str(log_path), flush=True)
            if diagnostics is not None:
                print('Installer diagnostics: '+str(diagnostics), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__, epilog='Requires macOS, Python 3.9+, Bash, system signing/sandbox tools, and Go (also for the portable package). Without --native-zip, gh downloads the latest signed public helper and verifies checksums. No agent/account/provider execution. TEST profiles are retained.')
    parser.add_argument('--binary',type=Path,help='prebuilt binary whose supported SourceCommit matches clean HEAD')
    parser.add_argument('--native-zip',type=Path,help='existing signed ClaudeNotifier.app.zip; installer verifies signature/attestation')
    parser.add_argument('--state-dir',type=Path,help='private mode-700 TEST directory outside checkout for caches/profiles (default: OS temporary cache by UID)')
    parser.add_argument('--go',default='go',help='Go executable for source build (default: go from PATH)')
    parser.add_argument('--gemini-cli',type=Path,help='explicit real Gemini CLI executable for TEST only (for example an isolated 0.62.0 install)')
    parser.add_argument('--qoder-cli',type=Path,help='explicit real Qoder CLI executable for isolated registration preview')
    parser.add_argument('--existing-config',action='store_true',help='initialize private TEST settings before installation to exercise config-only control roots')
    parser.add_argument('--plain',action='store_true',help='explicit accessible line prompts instead of automatic terminal UI')
    args = parser.parse_args()
    try:
        return preview(args)
    except (ValueError,OSError,subprocess.SubprocessError) as error:
        print('Preview failed: '+str(error),file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())

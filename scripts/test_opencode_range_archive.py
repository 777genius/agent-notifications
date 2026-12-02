"""Release archive admission regressions; no network or executable launch."""
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import MagicMock, patch

spec = importlib.util.spec_from_file_location(
    'source_e2e', Path(__file__).with_name('opencode-v226-source-e2e.py'))
source = importlib.util.module_from_spec(spec)
spec.loader.exec_module(source)


class LinuxArchiveTest(unittest.TestCase):
    def test_regular_executable_is_copied_and_duplicate_rejected(self):
        payload = b'TEST executable bytes'
        with tempfile.TemporaryDirectory() as directory, patch.object(source.sys, 'platform', 'linux'):
            root = Path(directory)
            archive = root / 'release.tar.gz'
            target = root / 'opencode'
            for names in (('opencode',), ('opencode', 'nested/opencode')):
                with tarfile.open(archive, 'w:gz') as packed:
                    for name in names:
                        member = tarfile.TarInfo(name)
                        member.size = len(payload)
                        packed.addfile(member, io.BytesIO(payload))
                if len(names) == 1:
                    self.assertEqual(source.extract_official_binary(archive, target),
                                     hashlib.sha256(payload).hexdigest())
                    self.assertEqual(target.read_bytes(), payload)
                    self.assertEqual(target.stat().st_mode & 0o700, 0o700)
                    target.unlink()
                else:
                    with self.assertRaisesRegex(RuntimeError, 'official_executable_not_unique'):
                        source.extract_official_binary(archive, target)
                    self.assertFalse(target.exists())

    def test_size_bound_before_opening_destination(self):
        # Synthetic member metadata exercises the policy without allocating hundreds of MiB.
        with tempfile.TemporaryDirectory() as directory, patch.object(source.sys, 'platform', 'linux'):
            root = Path(directory)
            for size, accepted in ((0, False), (250 * 1024 * 1024 + 1, True),
                                   (350 * 1024 * 1024, True), (350 * 1024 * 1024 + 1, False)):
                with self.subTest(size=size):
                    target = root / 'opencode'
                    member = tarfile.TarInfo('opencode')
                    member.size = size
                    packed = MagicMock()
                    packed.getmembers.return_value = [member]
                    packed.extractfile.return_value = io.BytesIO(b'TEST')
                    with patch.object(source.tarfile, 'open') as opened:
                        opened.return_value.__enter__.return_value = packed
                        if accepted:
                            source.extract_official_binary(root / 'release.tar.gz', target)
                            packed.extractfile.assert_called_once_with(member)
                            target.unlink()
                        else:
                            with self.assertRaisesRegex(RuntimeError, 'official_executable_not_unique'):
                                source.extract_official_binary(root / 'release.tar.gz', target)
                            packed.extractfile.assert_not_called()
                            self.assertFalse(target.exists())


class V1SdkFixtureTest(unittest.TestCase):
    def test_windows_npm_uses_literal_node_argv_and_requires_bundled_cli(self):
        spec = importlib.util.spec_from_file_location(
            'range_e2e', Path(__file__).with_name('opencode-range-e2e.py'))
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            node = Path(directory) / 'Node with spaces & symbols' / 'node.exe'
            cli = node.parent / 'node_modules' / 'npm' / 'bin' / 'npm-cli.js'
            env = {'PATH': str(node.parent)}
            with patch.object(module.sys, 'platform', 'win32'), \
                 patch.object(module.shutil, 'which', return_value=str(node)) as lookup:
                with self.assertRaisesRegex(RuntimeError, 'v1_sdk_npm_unavailable'):
                    module.v1_sdk_npm_command(env)
                cli.parent.mkdir(parents=True)
                cli.write_text('// fixture', encoding='utf-8')
                self.assertEqual(module.v1_sdk_npm_command(env), [str(node), str(cli)])
                lookup.assert_called_with('node.exe', path=env['PATH'])
                lookup.return_value = None
                with self.assertRaisesRegex(RuntimeError, 'v1_sdk_npm_unavailable'):
                    module.v1_sdk_npm_command(env)

    def test_exact_sdk_and_lock_required_in_both_config_roots(self):
        spec = importlib.util.spec_from_file_location(
            'range_e2e', Path(__file__).with_name('opencode-range-e2e.py'))
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        package, version = '@opencode-ai/plugin', '1.19.5'
        for bad_lock in (False, True):
            with self.subTest(bad_lock=bad_lock), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                config = root / 'config'
                config.mkdir()
                env = {'PATH': '/fixture/bin'}

                def install(command, **kwargs):
                    target = Path(command[command.index('--prefix') + 1])
                    self.assertEqual(command[-1], package + '@' + version)
                    self.assertIn('--ignore-scripts', command)
                    self.assertIn('--save-exact', command)
                    self.assertNotEqual(command[command.index('--userconfig') + 1],
                                        command[command.index('--globalconfig') + 1])
                    self.assertEqual(kwargs['env'], env)
                    manifest = target / 'node_modules' / package / 'package.json'
                    manifest.parent.mkdir(parents=True)
                    manifest.write_text(json.dumps({'name': package, 'version': version}), encoding='utf-8')
                    (target / 'package-lock.json').write_text(json.dumps({'packages': {
                        '': {'dependencies': {package: version}},
                        'node_modules/' + package: {
                            'version': '1.19.4' if bad_lock else version, 'integrity': 'sha512-TEST'}
                    }}), encoding='utf-8')
                    return MagicMock(returncode=0)

                with patch.object(module.shutil, 'which', return_value='/fixture/bin/npm'), \
                     patch.object(module.subprocess, 'run', side_effect=install) as execute:
                    if bad_lock:
                        with self.assertRaisesRegex(RuntimeError, 'v1_sdk_identity_unverified'):
                            module.seed_v1_sdk(root, {'config': config}, env, version)
                        self.assertEqual(execute.call_count, 1)
                    else:
                        module.seed_v1_sdk(root, {'config': config}, env, version)
                        self.assertEqual([call.kwargs['cwd'] for call in execute.call_args_list],
                                         [config / 'opencode', config])


if __name__ == '__main__':
    unittest.main()

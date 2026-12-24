package testenv

// CodexNativeCLIProbeSource is a self-contained Go TEST process. When the
// installed client selects an exact CODEX_HOME, it models native marketplace,
// plugin and app-server lifecycle, including selected user skill/MCP discovery.
// Without CODEX_HOME it preserves the original inert helper fixture. It never
// asserts that a real Codex installation was observed.
const CodexNativeCLIProbeSource = `package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func fail() { os.Exit(99) }
func read(root, name string) []byte {
	body, err := os.ReadFile(filepath.Join(root, name))
	if err != nil { fail() }
	return body
}
func write(root, name string, body []byte) {
	if os.WriteFile(filepath.Join(root, name), body, 0600) != nil { fail() }
}
func version(source string) string {
	var manifest struct { Name, Version string }
	body, err := os.ReadFile(filepath.Join(source, ".codex-plugin", "plugin.json"))
	if err != nil { body = read(source, "plugin.json") }
	if json.Unmarshal(body, &manifest) != nil || manifest.Name != "agent-notify" || manifest.Version == "" { fail() }
	return manifest.Version
}
type entry struct { Source, Version string }
type registry struct {
	Marketplaces map[string]string
	Installed map[string]entry
}
func load(root string) registry {
	state := registry{map[string]string{}, map[string]entry{}}
	body, err := os.ReadFile(filepath.Join(root, "TEST-native-registry.json"))
	if os.IsNotExist(err) { return state }
	if err != nil || json.Unmarshal(body, &state) != nil || state.Marketplaces == nil || state.Installed == nil { fail() }
	return state
}
func save(root string, state registry) {
	body, err := json.Marshal(state)
	if err != nil { fail() }
	write(root, "TEST-native-registry.json", body)
}
func absent() {
	_, _ = os.Stderr.WriteString("not configured or installed\n")
	os.Exit(1)
}
func serve(root string, state registry) {
	wd, err := os.Getwd()
	if err != nil { fail() }
	id, source, ver := "", "", ""
	for key, item := range state.Installed {
		if item.Source != wd { continue }
		if id != "" { fail() }
		id, source, ver = key, item.Source, item.Version
	}
	if id == "" { fail() }
	name, marketplace, ok := strings.Cut(id, "@")
	if !ok || name != "agent-notify" || marketplace == "" { fail() }
	// The actual selected package supplies the MCP identity. Do not invent
	// a passing server when the package contains a different component.
	var declared map[string]any
	if json.Unmarshal(read(source, "mcp.json"), &declared) != nil { fail() }
	servers, ok := declared["mcpServers"].(map[string]any)
	if !ok || len(servers) != 1 { fail() }
	serverName := ""
	for selected := range servers {
		if selected != "agent-notify" && selected != "agent-notifications" { fail() }
		serverName = selected
	}
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 4096), 1<<20)
	out := json.NewEncoder(os.Stdout)
	for step := 0; scan.Scan(); step++ {
		var row struct { ID int; Method string; Params map[string]any }
		if json.Unmarshal(scan.Bytes(), &row) != nil { fail() }
		switch step {
		case 0:
			if row.ID != 1 || row.Method != "initialize" { fail() }
			if out.Encode(map[string]any{"id":1,"result":map[string]any{"userAgent":"agentplugins/0.162.0","codexHome":root}}) != nil { fail() }
		case 1:
			if row.ID != 0 || row.Method != "initialized" { fail() }
		case 2:
			if row.ID != 3 || row.Method != "skills/list" || row.Params["forceReload"] != true { fail() }
			dirs, ok := row.Params["cwds"].([]any)
			if !ok || len(dirs) != 1 || dirs[0] != source { fail() }
			skill := map[string]any{"name":name+":agent-notifications","scope":"user","enabled":true,"pluginId":id,
				"path":filepath.Join(root,"plugins","cache",marketplace,name,ver,"skills","agent-notifications","SKILL.md")}
			if out.Encode(map[string]any{"id":3,"result":map[string]any{"data":[]any{map[string]any{"cwd":source,"errors":[]any{},"skills":[]any{skill}}}}}) != nil { fail() }
		case 3:
			if row.ID != 4 || row.Method != "mcpServerStatus/list" || row.Params["serverName"] != serverName || row.Params["detail"] != "toolsAndAuthOnly" { fail() }
			mcp := map[string]any{"name":serverName,"pluginId":id,"authStatus":"unsupported","runtimeStatus":"connected",
				"serverInfo":map[string]any{"name":serverName,"version":ver},"tools":map[string]any{}}
			if out.Encode(map[string]any{"id":4,"result":map[string]any{"data":[]any{mcp},"nextCursor":nil}}) != nil { fail() }
			return
		default:
			fail()
		}
	}
	fail()
}
func main() {
	root := os.Getenv("CODEX_HOME")
	// The same TEST binary also supplies inert package/helper bytes. Only an
	// explicit Codex profile enables the stateful installed CLI protocol.
	if root == "" {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true})
		return
	}
	if !filepath.IsAbs(root) { fail() }
	args := os.Args[1:]
	trace, err := os.OpenFile(filepath.Join(root, "TEST-trace"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil { fail() }
	_, err = trace.WriteString(strings.Join(args, " ") + "\n")
	closeErr := trace.Close()
	if err != nil || closeErr != nil { fail() }
	state := load(root)
	if len(args) == 1 && args[0] == "app-server" { serve(root, state); return }
	if len(args) == 5 && args[0] == "plugin" && args[1] == "marketplace" && args[2] == "add" && args[4] == "--json" {
		if !filepath.IsAbs(args[3]) { fail() }
		var catalog struct { Name string }
		if json.Unmarshal(read(args[3], ".agents/plugins/marketplace.json"), &catalog) != nil || catalog.Name == "" { fail() }
		state.Marketplaces[catalog.Name] = args[3]
	} else if len(args) == 4 && args[0] == "plugin" && args[1] == "add" && args[3] == "--json" {
		name, market, ok := strings.Cut(args[2], "@")
		source := state.Marketplaces[market]
		if !ok || name != "agent-notify" || market == "" || source == "" { fail() }
		state.Installed[args[2]] = entry{Source:source, Version:version(source)}
	} else if len(args) == 4 && args[0] == "plugin" && args[1] == "remove" && args[3] == "--json" {
		if _, ok := state.Installed[args[2]]; !ok { absent() }
		if _, err := os.Stat(filepath.Join(root, "TEST-refuse-native-remove")); err == nil { os.Exit(96) } else if !os.IsNotExist(err) { fail() }
		delete(state.Installed, args[2])
	} else if len(args) == 5 && args[0] == "plugin" && args[1] == "marketplace" && (args[2] == "remove" || args[2] == "update") && args[4] == "--json" {
		if _, ok := state.Marketplaces[args[3]]; !ok { absent() }
		if args[2] == "remove" {
			for id := range state.Installed {
				if strings.HasSuffix(id, "@"+args[3]) { fail() }
			}
			delete(state.Marketplaces, args[3])
		}
	} else if (len(args) == 3 || len(args) == 5 && args[2] == "--marketplace" && args[3] != "") &&
		args[0] == "plugin" && args[1] == "list" && args[len(args)-1] == "--json" {
		// --marketplace limits the listing to one marketplace, as the native CLI does.
		only := ""
		if len(args) == 5 { only = args[3] }
		entries := []any{}
		keys := make([]string, 0, len(state.Installed))
		for id := range state.Installed { keys = append(keys, id) }
		sort.Strings(keys)
		for _, id := range keys {
			item := state.Installed[id]
			name, market, ok := strings.Cut(id, "@")
			if !ok || name != "agent-notify" || market == "" || !filepath.IsAbs(item.Source) || item.Version == "" { fail() }
			if only != "" && market != only { continue }
			entries = append(entries, map[string]any{"pluginId":id,"name":name,"marketplaceName":market,
				"installed":true,"enabled":true,"version":item.Version,"source":map[string]any{"source":"local","path":item.Source}})
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"installed":entries})
		return
	} else { fail() }
	save(root, state)
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{})
}`

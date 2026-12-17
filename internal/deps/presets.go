package deps

// Topic presets: one click installs what agents need for a kind of work, such as editing video or
// modelling in 3D. A preset (catalog.json) is a list of needs, each ticked or not to start with, and
// the person can untick what they don't want. Its tools install like Setup's (they may be the same
// needs), and its skills and MCP servers go into a plugin of their own,
// <office data>/custom/plugins/<plugin>/, so every new session gets them, and Settings › Plugins
// turns them off.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// The presets' own tools, which Setup's list doesn't show.
func presetNeeds() []Need {
	return append([]Need{
		{
			ID: "node", Title: "Node.js", Feature: "Tools", Kind: KindTool, Pack: "video-editing", After: []string{"homebrew"},
			Why:   "Runs HyperFrames and Remotion (npx), which want Node 22 or newer.",
			Size:  "about 80 MB",
			Check: checkNode, Install: brewOnly("node", "your system's packages, or nodejs.org"),
		},
		{
			ID: "blender", Title: "Blender", Feature: "Tools", Kind: KindTool, Pack: "3d-modelling", After: []string{"homebrew"},
			Why:   "The free 3D app agents model, animate and render in.",
			Size:  "about 1 GB",
			Check: checkBlender, Install: installBlender,
		},
		{
			ID: "uv", Title: "uv", Feature: "Tools", Kind: KindTool, Pack: "3d-modelling",
			Why:   "Runs Python tools such as Blender's MCP server (uvx), each in its own place.",
			Size:  "about 40 MB",
			Check: func(e *Env) Found { return look(e, "uvx") }, Install: installUv,
		},
		{
			ID: "blender-addon", Title: "Blender's MCP add-on", Feature: "Tools", Kind: KindTool, Pack: "3d-modelling", After: []string{"uv", "blender"},
			Why:   "The add-on inside Blender that agents talk to; it starts by itself when Blender opens. Blender has to be closed while it's turned on.",
			Size:  "under 1 MB",
			Check: checkBlenderAddon, Install: installBlenderAddon,
		},
	}, videoNeeds()...)
}

// More kinds of need, for presets.
const (
	KindSkill = "skill" // agent skills, put in a preset's plugin
	KindMCP   = "mcp"   // an MCP server, put in a preset's plugin
)

// PresetView is a preset as the pane shows it.
type PresetView struct {
	ID    string           `json:"id"`
	Title string           `json:"title"`
	Why   string           `json:"why"`
	Items []PresetItemView `json:"items"`
}

// PresetItemView is a need in a preset, and whether it starts ticked.
type PresetItemView struct {
	Item
	Picked bool `json:"picked"`
}

// Market is the marketplace: the presets, and every skill and MCP server on its own.
type Market struct {
	Presets []PresetView `json:"presets"`
	Skills  []Item       `json:"skills"`
	Servers []Item       `json:"servers"`
}

// Market is the presets on this computer, and the catalog's skills and servers, with where each
// of their needs stands.
func (m *Manager) Market() Market {
	m.refreshSoon()
	out := Market{Presets: []PresetView{}, Skills: []Item{}, Servers: []Item{}}
	byID := map[string]Item{}
	for _, it := range m.items() {
		byID[it.ID] = it
		switch it.Kind {
		case KindSkill:
			out.Skills = append(out.Skills, it)
		case KindMCP:
			out.Servers = append(out.Servers, it)
		}
	}
	// A preset that needs something only another system has (Wan on a Mac) isn't offered here.
	m.cat.RLock()
	other := map[string]bool{}
	for _, n := range m.Needs {
		if len(n.OS) > 0 && !slices.Contains(n.OS, m.goos()) {
			other[n.ID] = true
		}
	}
	m.cat.RUnlock()
presets:
	for _, p := range m.presets() {
		v := PresetView{ID: p.ID, Title: p.Title, Why: p.Why, Items: []PresetItemView{}}
		for _, pi := range p.Items {
			if other[pi.Need] && !pi.Off {
				continue presets
			}
			if it, ok := byID[pi.Need]; ok {
				v.Items = append(v.Items, PresetItemView{Item: it, Picked: !pi.Off})
			}
		}
		out.Presets = append(out.Presets, v)
	}
	return out
}

func (m *Manager) presets() []Preset {
	m.cat.RLock()
	defer m.cat.RUnlock()
	if m.Catalog != nil {
		return m.Catalog.Presets
	}
	return builtin().Presets
}

// expand turns a preset's id into the needs it installs when nothing is unticked.
func (m *Manager) expand(ids []string) []string {
	var out []string
	for _, id := range ids {
		i := slices.IndexFunc(m.presets(), func(p Preset) bool { return p.ID == id })
		if i < 0 {
			out = append(out, id)
			continue
		}
		for _, pi := range m.presets()[i].Items {
			if _, ok := m.need(pi.Need); ok && !pi.Off {
				out = append(out, pi.Need)
			}
		}
	}
	return out
}

// Remove takes skills and MCP servers away again (a preset's id is all of its own), and the
// plugin they were in once nothing is left in it. Tools stay: other things may use them.
func (m *Manager) Remove(ids ...string) error {
	var needs []Need
	for _, id := range m.expandAll(ids) {
		n, ok := m.need(id)
		if !ok {
			return fmt.Errorf("%w: %s", ErrUnknown, id)
		}
		if n.Remove != nil {
			needs = append(needs, n)
		}
	}
	for _, n := range needs {
		m.mu.Lock()
		j := m.jobs[n.ID]
		m.mu.Unlock()
		if j != nil && (j.view().State == Queued || j.view().State == Running) {
			return fmt.Errorf("%s is installing", n.Title)
		}
	}
	for _, n := range needs {
		if err := n.Remove(m.Env); err != nil {
			return err
		}
		m.mu.Lock()
		delete(m.checked, n.ID)
		delete(m.jobs, n.ID)
		m.mu.Unlock()
		tidyPlugin(m.Env, n.Pack)
	}
	return nil
}

// expandAll turns a preset's id into every one of its needs, ticked or not.
func (m *Manager) expandAll(ids []string) []string {
	var out []string
	for _, id := range ids {
		i := slices.IndexFunc(m.presets(), func(p Preset) bool { return p.ID == id })
		if i < 0 {
			out = append(out, id)
			continue
		}
		for _, pi := range m.presets()[i].Items {
			if _, ok := m.need(pi.Need); ok {
				out = append(out, pi.Need)
			}
		}
	}
	return out
}

// ---- The preset's plugin ----------------------------------------------------------------------

// pluginDir is a preset's plugin folder: a plugin of the machine's customization (internal/custom).
func pluginDir(e *Env, pack string) string {
	if e.DataDir == "" {
		return ""
	}
	return filepath.Join(e.DataDir, "custom", "plugins", pack)
}

// ensurePlugin makes a preset's plugin folder, with its plugin.json.
func ensurePlugin(e *Env, pack string) (string, error) {
	dir := pluginDir(e, pack)
	if dir == "" {
		return "", errors.New("this office keeps no data to put it in")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	manifest := filepath.Join(dir, "plugin.json")
	if _, err := os.Stat(manifest); err == nil {
		return dir, nil
	}
	desc := "Installed from Settings › Marketplace"
	for _, p := range builtin().Presets {
		if p.ID == pack {
			desc = p.Title + ": " + p.Why
		}
	}
	b, _ := json.MarshalIndent(map[string]string{"name": pack, "description": desc, "version": "preset"}, "", "  ")
	return dir, os.WriteFile(manifest, append(b, '\n'), 0o600)
}

// checkSkills says whether every one of a preset's skill folders is in its plugin.
func checkSkills(pack string, paths []string) func(*Env) Found {
	return func(e *Env) Found {
		dir := pluginDir(e, pack)
		if dir == "" {
			return Found{Note: "This office keeps no data"}
		}
		for _, p := range paths {
			if _, err := os.Stat(filepath.Join(dir, "skills", filepath.Base(p), "SKILL.md")); err != nil {
				return Found{Note: "Not installed"}
			}
		}
		return Found{OK: true, Where: filepath.Join(dir, "skills")}
	}
}

// installSkills takes skill folders from a repository's newest commit (a shallow, sparse clone, so
// only those folders come down) and puts them in the preset's plugin, replacing what was there.
func installSkills(pack, repo string, paths []string) func(context.Context, *Env, *Job) error {
	return func(ctx context.Context, e *Env, j *Job) error {
		git, err := gitCmd(e)
		if err != nil {
			return err
		}
		dir, err := ensurePlugin(e, pack)
		if err != nil {
			return err
		}
		work, err := os.MkdirTemp(filepath.Join(e.DataDir), ".skills-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(work)
		j.Step("Fetching the skills from " + strings.TrimPrefix(repo, "https://github.com/"))
		if err := e.Run(ctx, j, "", git, "clone", "--depth=1", "--filter=blob:none", "--sparse", "--progress", repo, work); err != nil {
			return err
		}
		if err := e.Run(ctx, j, work, git, append([]string{"sparse-checkout", "set", "--no-cone"}, paths...)...); err != nil {
			return err
		}
		j.Step("Putting them in the preset's plugin")
		for _, p := range paths {
			src := filepath.Join(work, filepath.FromSlash(p))
			if _, err := os.Stat(filepath.Join(src, "SKILL.md")); err != nil {
				return fmt.Errorf("%s has no %s any more", repo, p)
			}
			dest := filepath.Join(dir, "skills", filepath.Base(p))
			if err := replaceDir(src, dest); err != nil {
				return err
			}
		}
		return nil
	}
}

// replaceDir copies a folder's files (not links) to dest, swapping it in whole.
func replaceDir(src, dest string) error {
	tmp := dest + ".new"
	_ = os.RemoveAll(tmp)
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		to := filepath.Join(tmp, rel)
		switch {
		case d.IsDir():
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(to, 0o755)
		case d.Type().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			info, _ := d.Info()
			mode := os.FileMode(0o644)
			if info != nil && info.Mode()&0o111 != 0 {
				mode = 0o755
			}
			return os.WriteFile(to, b, mode)
		}
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	_ = os.RemoveAll(dest)
	return os.Rename(tmp, dest)
}

// gitCmd is git, or why there's none. A Mac's comes with Apple's command line tools.
func gitCmd(e *Env) (string, error) {
	if runtime.GOOS == "darwin" && exec.Command("/usr/bin/xcode-select", "-p").Run() != nil && e.Look("git") == "/usr/bin/git" {
		_ = exec.Command("/usr/bin/xcode-select", "--install").Start()
		return "", errors.New("fetching skills takes git, from Apple's command line tools: their installer just opened, so finish it, then press Install again")
	}
	if g := e.Look("git"); g != "" {
		return g, nil
	}
	return "", errors.New("fetching skills takes git, and it isn't installed")
}

// mcpFile is a plugin's mcp.json, as Claude Code writes one.
type mcpFile struct {
	MCPServers map[string]json.RawMessage `json:"mcpServers"`
}

func readMCP(path string) (mcpFile, error) {
	f := mcpFile{MCPServers: map[string]json.RawMessage{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	if f.MCPServers == nil {
		f.MCPServers = map[string]json.RawMessage{}
	}
	return f, nil
}

// checkServer says whether the preset's plugin has an MCP server of that name.
func checkServer(pack, name string) func(*Env) Found {
	return func(e *Env) Found {
		dir := pluginDir(e, pack)
		if dir == "" {
			return Found{Note: "This office keeps no data"}
		}
		f, err := readMCP(filepath.Join(dir, "mcp.json"))
		if err != nil {
			return Found{Note: err.Error()}
		}
		if _, ok := f.MCPServers[name]; ok {
			return Found{OK: true, Where: filepath.Join(dir, "mcp.json")}
		}
		return Found{Note: "Not added"}
	}
}

// installServer adds an MCP server to the preset's plugin's mcp.json.
func installServer(pack, name string, server func(*Env) (map[string]any, error)) func(context.Context, *Env, *Job) error {
	return func(ctx context.Context, e *Env, j *Job) error {
		s, err := server(e)
		if err != nil {
			return err
		}
		dir, err := ensurePlugin(e, pack)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, "mcp.json")
		f, err := readMCP(path)
		if err != nil {
			return err
		}
		j.Step("Adding the " + name + " MCP server")
		raw, _ := json.Marshal(s)
		f.MCPServers[name] = raw
		return writeMCP(path, f)
	}
}

func writeMCP(path string, f mcpFile) error {
	b, _ := json.MarshalIndent(f, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// removeSkills takes a catalog entry's skill folders out of its plugin.
func removeSkills(pack string, paths []string) func(*Env) error {
	return func(e *Env) error {
		dir := pluginDir(e, pack)
		if dir == "" {
			return nil
		}
		for _, p := range paths {
			if err := os.RemoveAll(filepath.Join(dir, "skills", filepath.Base(p))); err != nil {
				return err
			}
		}
		return nil
	}
}

// removeServer takes an MCP server out of its plugin's mcp.json.
func removeServer(pack, name string) func(*Env) error {
	return func(e *Env) error {
		dir := pluginDir(e, pack)
		if dir == "" {
			return nil
		}
		path := filepath.Join(dir, "mcp.json")
		f, err := readMCP(path)
		if err != nil {
			return err
		}
		delete(f.MCPServers, name)
		if len(f.MCPServers) == 0 {
			return os.Remove(path)
		}
		return writeMCP(path, f)
	}
}

// tidyPlugin takes a plugin folder away once nothing but its plugin.json (and an empty skills/)
// is left.
func tidyPlugin(e *Env, pack string) {
	dir := pluginDir(e, pack)
	if dir == "" {
		return
	}
	_ = os.Remove(filepath.Join(dir, "skills"))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, x := range entries {
		if x.Name() != "plugin.json" {
			return
		}
	}
	_ = os.RemoveAll(dir)
}

// ---- Node -----------------------------------------------------------------------------------------

func checkNode(e *Env) Found {
	node := e.Look("node")
	if node == "" {
		return Found{Note: "Not installed"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, node, "--version").Output()
	v := strings.TrimPrefix(strings.TrimSpace(string(out)), "v")
	var major int
	if _, err := fmt.Sscanf(v, "%d", &major); err == nil && major < 22 {
		return Found{Where: node, Note: "Node " + v + " is too old: HyperFrames wants 22 or newer (brew upgrade node)"}
	}
	return Found{OK: true, Where: node}
}

// ---- uv -------------------------------------------------------------------------------------------

func installUv(ctx context.Context, e *Env, j *Job) error {
	if e.Brew() != "" {
		return e.BrewInstall(ctx, j, "uv")
	}
	// uv's own installer, which puts uv and uvx in ~/.local/bin and leaves the shell's files alone.
	j.Step("Running uv's installer")
	return e.Run(ctx, j, "", "/bin/sh", "-c", "curl -LsSf https://astral.sh/uv/install.sh | env UV_NO_MODIFY_PATH=1 sh")
}

// ---- Blender --------------------------------------------------------------------------------------

// blenderApp is where Blender is on a Mac.
const blenderApp = "/Applications/Blender.app/Contents/MacOS/Blender"

func blenderBin(e *Env) string {
	if runtime.GOOS == "darwin" {
		if st, err := os.Stat(blenderApp); err == nil && !st.IsDir() {
			return blenderApp
		}
		if p := filepath.Join(e.Home, blenderApp); fileThere(p) {
			return p
		}
	}
	return e.Look("blender")
}

func fileThere(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func checkBlender(e *Env) Found {
	if p := blenderBin(e); p != "" {
		return Found{OK: true, Where: p}
	}
	return Found{Note: "Not installed"}
}

func installBlender(ctx context.Context, e *Env, j *Job) error {
	brew := e.Brew()
	if brew == "" {
		if runtime.GOOS == "darwin" {
			return errors.New("install Homebrew first")
		}
		return errors.New("install it with your system's packages: sudo snap install blender --classic")
	}
	j.Step("brew install --cask blender")
	return e.Run(ctx, j, "", brew, "install", "--cask", "blender")
}

// blenderConfig is where Blender keeps each version's settings and add-ons.
func blenderConfig(e *Env) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(e.Home, "Library", "Application Support", "Blender")
	}
	return filepath.Join(e.Home, ".config", "blender")
}

func checkBlenderAddon(e *Env) Found {
	found, _ := filepath.Glob(filepath.Join(blenderConfig(e), "*", "scripts", "addons", "blender_mcp.py"))
	if len(found) > 0 {
		return Found{OK: true, Where: found[len(found)-1]}
	}
	return Found{Note: "Not in Blender yet"}
}

// installBlenderAddon copies the add-on into Blender with its own installer, then turns it on by
// running Blender in the background (which needs Blender closed, and opened once before so it has
// its settings). Its other setup isn't used: it would change the person's own Claude and Codex.
func installBlenderAddon(ctx context.Context, e *Env, j *Job) error {
	uvx, blender := e.Look("uvx"), blenderBin(e)
	if uvx == "" {
		return errors.New("install uv first")
	}
	if blender == "" {
		return errors.New("install Blender first")
	}
	if m, _ := filepath.Glob(filepath.Join(blenderConfig(e), "[0-9]*")); len(m) == 0 {
		return errors.New("open Blender once first (it asks about its settings the first time), quit it, then press Install again")
	}
	if runtime.GOOS == "darwin" && exec.Command("/usr/bin/pgrep", "-x", "Blender").Run() == nil {
		return errors.New("quit Blender first: the add-on is turned on while it's closed")
	}
	j.Step("Copying the add-on into Blender")
	if err := e.Run(ctx, j, "", uvx, "mcp-for-blender", "install-addon"); err != nil {
		return err
	}
	j.Step("Turning it on")
	return e.Run(ctx, j, "", blender, "--background", "--python-expr",
		"import addon_utils, bpy; addon_utils.enable('blender_mcp', default_set=True); bpy.ops.wm.save_userpref()")
}

// blenderServer is how an agent starts Blender's MCP server: uvx by its full path, since a worker
// may not have ~/.local/bin on its PATH.
func blenderServer(e *Env) (map[string]any, error) {
	uvx := e.Look("uvx")
	if uvx == "" {
		return nil, errors.New("install uv first")
	}
	return map[string]any{"command": uvx, "args": []string{"mcp-for-blender"}, "env": map[string]string{"DISABLE_TELEMETRY": "true"}}, nil
}

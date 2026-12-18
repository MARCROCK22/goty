// Package lsp implements goty-lsp, a language server for goty that wraps
// gopls.
//
// goty-lsp sits between the editor and a gopls process. gopls never sees a
// .goty file: for every NAME.goty in the workspace, goty-lsp opens a virtual
// NAME.go in gopls holding its translation, and keeps it up to date as the
// editor changes the .goty file or the file changes on disk. Messages pass
// through with the names of virtual files rewritten: NAME.goty on the
// editor's side, NAME.go on gopls's side. Real .go files pass through
// untouched, so goty-lsp serves a whole Go and goty project with one gopls.
package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"goty/internal/transpile"
)

// Options configure Serve.
type Options struct {
	Gopls     string   // path of the gopls executable
	GoplsArgs []string // arguments for gopls
	Stderr    io.Writer
	Trace     io.Writer // if not nil, gets every message both ways
}

// Serve talks LSP with the editor on in and out, with a gopls process
// behind it, until the editor exits or gopls dies.
func Serve(ctx context.Context, in io.Reader, out io.Writer, opts Options) error {
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	cmd := exec.CommandContext(ctx, opts.Gopls, opts.GoplsArgs...)
	cmd.Stderr = opts.Stderr
	toGopls, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	fromGopls, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting gopls: %w", err)
	}
	p := newProxy(newStream(in, out), newStream(fromGopls, toGopls), opts.Stderr)
	if opts.Trace != nil {
		t := &tracer{w: opts.Trace}
		p.client.trace, p.client.traceName = t, "editor"
		p.server.trace, p.server.traceName = t, "gopls"
	}

	serverDone := make(chan error, 1)
	go func() { serverDone <- p.fromServer() }()
	clientDone := make(chan error, 1)
	go func() { clientDone <- p.fromClient() }()

	var result error
	select {
	case err := <-clientDone:
		// The editor exited or went away: let gopls finish.
		if !errors.Is(err, errExit) && !errors.Is(err, io.EOF) {
			result = err
		}
		toGopls.Close()
		select {
		case <-serverDone:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-serverDone
		}
	case err := <-serverDone:
		result = goplsEnded(err, p.exited())
		if result != nil {
			cmd.Process.Kill()
		}
	}
	if err := cmd.Wait(); err != nil && result == nil && !p.exited() {
		result = fmt.Errorf("gopls: %w", err)
	}
	return result
}

// errExit ends the editor loop when the editor sends exit.
var errExit = errors.New("exit")

// goplsEnded is what Serve returns when the gopls loop ends first, with err.
// gopls exits when the editor sends exit, and the gopls loop can see that
// before the editor loop returns; the editor loop marks the exit before it
// passes it on, so exited tells the two apart.
func goplsEnded(err error, exited bool) error {
	switch {
	case err != nil && !errors.Is(err, io.EOF):
		return err
	case exited:
		return nil
	default:
		return errors.New("gopls exited")
	}
}

// A document is a .goty file that gopls sees as a virtual .go file.
//
// Only the editor loop changes documents. The fields the renamers read from
// the gopls loop (clientURI, realGo) change under proxy.mu.
type document struct {
	goty, goPath string
	clientURI    string // the URI the editor uses for the .goty file, while it has it open
	open         bool   // the editor has it open: text is the editor's
	onDisk       bool   // the file exists: text is the file's unless open
	text         []byte // the goty source
	version      int32  // the editor's version while open; otherwise 0, as for files on disk

	realGo   bool   // a real .go file with the virtual file's name exists
	inGopls  bool   // gopls has the virtual file open
	goText   []byte // the virtual file's content, as gopls has it
	diagShow bool   // the editor shows goty-lsp's conflict error on it
}

// A folder is a workspace folder.
type folder struct {
	path, uri, name string
	// roots are the directories whose .goty files belong to the workspace
	// through this folder: see workspaceRoots.
	roots []string
}

type proxy struct {
	client, server *stream
	log            io.Writer

	// Only the editor loop uses these.
	folders []folder  // workspace folders
	trigger *document // the reload trigger, while open in gopls: see reloadWorkspace
	expand  bool      // gopls's expandWorkspaceToModule setting
	goEnv   []string  // gopls's env setting, as VAR=value

	mu           sync.Mutex
	enc          encoding             // position encoding agreed with gopls
	initializeID string               // JSON of the initialize request's ID
	docs         map[string]*document // by .goty path; documents are never removed
	virtual      map[string]*document // by virtual .go path
	didExit      bool
	verboseWork  bool                // gopls reports the diagnosis of each change as work
	works        map[string][]string // by diagnosis title: how to label the next ones (see progress.go)
	triggers     map[string]bool     // paths of the reload triggers: see reloadWorkspace

	toServer, toClient renamer
	hasDocs            atomic.Bool // there are documents: names to rename
}

func newProxy(client, server *stream, log io.Writer) *proxy {
	p := &proxy{
		client:   client,
		server:   server,
		log:      log,
		docs:     map[string]*document{},
		virtual:  map[string]*document{},
		works:    map[string][]string{},
		triggers: map[string]bool{},
	}
	p.toServer = renamer{from: ".goty", active: p.hasDocs.Load, rename: func(path string) (string, string, bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		d := p.docs[path]
		if d == nil || d.realGo {
			return "", "", false
		}
		return d.goPath, uriFromPath(d.goPath), true
	}}
	p.toClient = renamer{from: ".go", active: p.hasDocs.Load, rename: func(path string) (string, string, bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		d := p.virtual[path]
		if d == nil || d.realGo {
			return "", "", false
		}
		uri := d.clientURI
		if uri == "" {
			uri = uriFromPath(d.goty)
		}
		return d.goty, uri, true
	}}
	return p
}

func (p *proxy) exited() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.didExit
}

// fromClient handles the messages the editor sends.
func (p *proxy) fromClient() error {
	for {
		body, err := p.client.read()
		if err != nil {
			return err
		}
		m, err := parseMessage(body)
		if err != nil {
			return fmt.Errorf("invalid message from the editor: %w", err)
		}
		forward, rewrite := true, true
		switch m.Method {
		case "initialize":
			p.initialize(m)
		case "initialized":
			// gopls loads the workspace when it gets initialized, before it
			// has the virtual files, and reports that as the initial load;
			// goty-lsp makes it load again once it has them (see
			// reloadWorkspace), and that is the initial load the editor
			// must see.
			paths := p.scanFolders(p.folders)
			p.expectLoad(len(paths) > 0)
			if err := p.server.write(body); err != nil {
				return err
			}
			forward = false
			err = p.openWorkspace(paths)
		case "textDocument/didOpen":
			forward, err = p.didOpen(m.Params)
			rewrite = false // the text of a .go file stays as it is
		case "textDocument/didChange":
			forward, err = p.didChange(m.Params)
			rewrite = false
		case "textDocument/didClose":
			forward, err = p.didClose(m.Params)
		case "textDocument/didSave":
			forward, err = p.didSave(m.Params)
		case "workspace/didChangeWatchedFiles":
			err = p.didChangeWatchedFiles(m.Params)
		case "workspace/didChangeWorkspaceFolders":
			forward = false
			err = p.changeFolders(body, m.Params)
		case "textDocument/formatting":
			var done bool
			done, err = p.formatting(m)
			forward = !done
		case "exit":
			p.mu.Lock()
			p.didExit = true
			p.mu.Unlock()
			if err := p.server.write(body); err != nil {
				return err
			}
			return errExit
		}
		if err != nil {
			return err
		}
		if forward {
			if rewrite {
				body = p.toServer.rewrite(body)
			}
			p.expectWork(m.Method, "")
			if err := p.server.write(body); err != nil {
				return err
			}
		}
	}
}

// fromServer handles the messages gopls sends.
func (p *proxy) fromServer() error {
	for {
		body, err := p.server.read()
		if err != nil {
			return err
		}
		m, err := parseMessage(body)
		if err != nil {
			return fmt.Errorf("invalid message from gopls: %w", err)
		}
		switch m.Method {
		case "$/progress":
			body = p.relabelWork(body, m.Params)
		case "client/registerCapability":
			body = watchGoty(body)
		case "textDocument/publishDiagnostics":
			if p.isTrigger(m.Params) {
				continue
			}
			body = p.filterClosed(body, m.Params)
		}
		if m.isResponse() {
			p.mu.Lock()
			isInit := p.initializeID != "" && string(m.ID) == p.initializeID
			p.mu.Unlock()
			if isInit {
				var r struct {
					Capabilities struct {
						PositionEncoding string `json:"positionEncoding"`
					} `json:"capabilities"`
				}
				if json.Unmarshal(m.Result, &r) == nil {
					p.mu.Lock()
					p.enc = parseEncoding(r.Capabilities.PositionEncoding)
					p.mu.Unlock()
				}
			}
		}
		if err := p.client.write(p.toClient.rewrite(body)); err != nil {
			return err
		}
	}
}

func (p *proxy) initialize(m message) {
	var params struct {
		RootURI          string `json:"rootUri"`
		WorkspaceFolders []struct {
			URI  string `json:"uri"`
			Name string `json:"name"`
		} `json:"workspaceFolders"`
		Capabilities struct {
			Window struct {
				WorkDoneProgress bool `json:"workDoneProgress"`
			} `json:"window"`
		} `json:"capabilities"`
		InitializationOptions struct {
			VerboseWorkDoneProgress bool           `json:"verboseWorkDoneProgress"`
			ExpandWorkspaceToModule *bool          `json:"expandWorkspaceToModule"`
			Env                     map[string]any `json:"env"`
		} `json:"initializationOptions"`
	}
	json.Unmarshal(m.Params, &params)
	opts := params.InitializationOptions
	p.expand = opts.ExpandWorkspaceToModule == nil || *opts.ExpandWorkspaceToModule
	for k, v := range opts.Env {
		p.goEnv = append(p.goEnv, k+"="+fmt.Sprint(v))
	}
	for _, f := range params.WorkspaceFolders {
		if path := pathFromURI(f.URI); path != "" {
			p.folders = append(p.folders, p.newFolder(path, f.URI, f.Name))
		}
	}
	if len(params.WorkspaceFolders) == 0 {
		// gopls's one folder: see its Initialize.
		if path := pathFromURI(params.RootURI); path != "" {
			p.folders = append(p.folders, p.newFolder(path, params.RootURI, filepath.Base(path)))
		}
	}
	p.mu.Lock()
	p.initializeID = string(m.ID)
	p.verboseWork = params.Capabilities.Window.WorkDoneProgress && params.InitializationOptions.VerboseWorkDoneProgress
	p.mu.Unlock()
}

// newFolder returns the workspace folder at path.
func (p *proxy) newFolder(path, uri, name string) folder {
	path = filepath.Clean(path)
	return folder{path: path, uri: uri, name: name, roots: p.workspaceRoots(path)}
}

// workspaceRoots returns the directories whose .goty files belong to the
// workspace through the folder at dir: the folder, and, as gopls's
// expandWorkspaceToModule setting has it, the main modules of the folder,
// which may lie around it. Those are the directories gopls loads packages
// from for the folder.
func (p *proxy) workspaceRoots(dir string) []string {
	if !p.expand {
		return []string{dir}
	}
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Dir}}")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), p.goEnv...)
	out, err := cmd.Output()
	if err != nil {
		return []string{dir} // not in a module: gopls loads only the folder
	}
	// Keep the outermost directories: the walk from one finds the files of
	// the others in it.
	dirs := append([]string{dir}, strings.Split(strings.TrimSpace(string(out)), "\n")...)
	var roots []string
	for i, d := range dirs {
		inner := slices.ContainsFunc(dirs, func(o string) bool { return o != d && inDir(d, o) })
		if d != "" && !inner && !slices.Contains(dirs[:i], d) {
			roots = append(roots, d)
		}
	}
	return roots
}

// openWorkspace opens in gopls the .goty files at paths, the ones of the
// workspace folders.
func (p *proxy) openWorkspace(paths []string) error {
	if err := p.openPaths(paths); err != nil {
		return err
	}
	if len(paths) == 0 {
		return nil
	}
	return p.reloadWorkspace(p.folders, iwlTitle)
}

// watchGoty returns gopls's client/registerCapability request with the
// .goty files added to the files it asks the editor to watch: goty-lsp
// follows the .goty files on disk itself. For every pattern of the form
// BASE/**/..., where gopls watches the files of a directory, the editor
// watches BASE/**/*.goty too. Adding them to gopls's registrations, rather
// than registering a watcher of its own, keeps them for clients that keep
// only the last registration.
func watchGoty(body []byte) []byte {
	if !bytes.Contains(body, []byte(`"workspace/didChangeWatchedFiles"`)) {
		return body
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber() // keep numbers as they are
	if dec.Decode(&m) != nil {
		return body
	}
	params, _ := m["params"].(map[string]any)
	regs, _ := params["registrations"].([]any)
	changed := false
	for _, r := range regs {
		reg, _ := r.(map[string]any)
		opts, _ := reg["registerOptions"].(map[string]any)
		if reg["method"] != "workspace/didChangeWatchedFiles" || opts == nil {
			continue
		}
		watchers, _ := opts["watchers"].([]any)
		var added []any
		seen := map[string]bool{}
		add := func(glob any) {
			key, _ := json.Marshal(glob)
			if !seen[string(key)] {
				seen[string(key)] = true
				added = append(added, map[string]any{"globPattern": glob})
			}
		}
		for _, w := range watchers {
			w, _ := w.(map[string]any)
			switch glob := w["globPattern"].(type) {
			case string:
				if i := strings.Index(glob, "**/"); i >= 0 {
					add(glob[:i] + "**/*.goty")
				}
			case map[string]any: // a RelativePattern
				if pattern, _ := glob["pattern"].(string); strings.HasPrefix(pattern, "**/") {
					add(map[string]any{"baseUri": glob["baseUri"], "pattern": "**/*.goty"})
				}
			}
		}
		if len(added) == 0 {
			add("**/*.goty")
		}
		opts["watchers"] = append(watchers, added...)
		changed = true
	}
	if !changed {
		return body
	}
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// scanFolders returns the workspace's .goty files in folders.
func (p *proxy) scanFolders(folders []folder) []string {
	var roots []string
	for _, f := range folders {
		roots = append(roots, f.roots...)
	}
	return p.scanDirs(roots)
}

// scanDirs returns the workspace's .goty files under dirs.
func (p *proxy) scanDirs(dirs []string) []string {
	var paths []string
	for _, dir := range dirs {
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != dir && skippedDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() && p.inWorkspace(path) {
				paths = append(paths, path)
			}
			return nil
		})
	}
	return paths
}

// openPaths opens in gopls the .goty files at paths.
func (p *proxy) openPaths(paths []string) error {
	for _, path := range paths {
		if err := p.reload(path); err != nil {
			return err
		}
	}
	return nil
}

// reloadTrigger is the file, relative to a workspace folder, whose change
// makes gopls load its workspace again: see reloadWorkspace. It does not
// exist.
var reloadTrigger = filepath.Join(".goty-lsp", "vendor", "modules.txt")

// reloadWorkspace has gopls load its workspace again once goty-lsp has
// opened the virtual files of folders.
//
// gopls loads the packages of a workspace folder as soon as the folder is
// added, from the files it has then. It must find the virtual files too, but
// goty-lsp can only open them once gopls has set up the folder: a file opened
// before that would make gopls set up the file's directory as a folder of its
// own. gopls loads everything again whenever a file named vendor/modules.txt
// changes, even one that exists only in the editor, so goty-lsp opens
// reloadTrigger under the first folder, and changes it for later reloads.
// The trigger stays open while there are virtual files: closing it would be
// one more change, and gopls would load again. (Removing the folder and
// adding it again would reload it too, but gopls logs an error when the
// folder has several builds, as for nested modules. A change on disk would
// also do, but gopls takes those in after a delay, not in order with the
// editor's messages.)
//
// The editor sees the diagnosis after the reload with the title label, or as
// goty-lsp's if label is "".
func (p *proxy) reloadWorkspace(folders []folder, label string) error {
	if p.trigger != nil {
		p.trigger.version++
		return p.notifyServer("textDocument/didChange", label, map[string]any{
			"textDocument":   map[string]any{"uri": uriFromPath(p.trigger.goPath), "version": p.trigger.version},
			"contentChanges": []contentChange{{Text: ""}},
		})
	}
	if len(folders) == 0 {
		return nil
	}
	p.trigger = &document{goPath: filepath.Join(folders[0].path, reloadTrigger), version: 1}
	p.mu.Lock()
	p.triggers[p.trigger.goPath] = true
	p.mu.Unlock()
	return p.notifyServer("textDocument/didOpen", label, map[string]any{"textDocument": map[string]any{
		"uri": uriFromPath(p.trigger.goPath), "languageId": "plaintext", "version": p.trigger.version, "text": "",
	}})
}

// closeTrigger closes the reload trigger in gopls once no virtual file is
// left: gopls counts it as a file with unsaved changes, and refuses some
// commands while there are any.
func (p *proxy) closeTrigger() error {
	if p.trigger == nil {
		return nil
	}
	p.mu.Lock()
	for _, d := range p.docs {
		if d.inGopls {
			p.mu.Unlock()
			return nil
		}
	}
	p.mu.Unlock()
	uri := uriFromPath(p.trigger.goPath)
	p.trigger = nil
	return p.notifyServer("textDocument/didClose", "", map[string]any{"textDocument": map[string]any{"uri": uri}})
}

// filterClosed returns a publishDiagnostics message about a virtual file as
// gopls would send it if it did not have the virtual file open, when the
// editor does not have the .goty file open: every virtual file is open in
// gopls, and gopls reports some diagnostics only for open files. It drops
//   - the hints, which gopls shows only in open files;
//   - every diagnostic, if the file is orphaned: gopls has it in no package
//     of the workspace. gopls diagnoses an orphaned file only if it is open,
//     with a warning that says why (see orphanedFileDiagnostics in gopls).
func (p *proxy) filterClosed(body []byte, params json.RawMessage) []byte {
	const hint = 4 // DiagnosticSeverity.Hint
	var v struct {
		URI         string       `json:"uri"`
		Diagnostics []diagnostic `json:"diagnostics"`
	}
	if json.Unmarshal(params, &v) != nil {
		return body
	}
	hints, orphaned := false, false
	for _, d := range v.Diagnostics {
		hints = hints || d.Severity == hint
		orphaned = orphaned || isOrphanWarning(d)
	}
	if !hints && !orphaned {
		return body
	}
	p.mu.Lock()
	d := p.virtual[pathFromURI(v.URI)]
	closed := d != nil && !d.realGo && d.clientURI == ""
	p.mu.Unlock()
	if !closed {
		return body
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if dec.Decode(&m) != nil {
		return body
	}
	mparams, _ := m["params"].(map[string]any)
	diags, _ := mparams["diagnostics"].([]any)
	if orphaned {
		diags = diags[:0]
	}
	mparams["diagnostics"] = slices.DeleteFunc(diags, func(d any) bool {
		diag, _ := d.(map[string]any)
		return diag["severity"] == json.Number(fmt.Sprint(hint))
	})
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// isOrphanWarning reports whether d is the warning gopls gives an open file
// it has in no package of the workspace.
func isOrphanWarning(d diagnostic) bool {
	const warning = 2 // DiagnosticSeverity.Warning
	if d.Source != "go list" || d.Severity != warning {
		return false
	}
	for _, prefix := range []string{"initialization failed: ", "No packages found for open file ", "This file is within module "} {
		if strings.HasPrefix(d.Message, prefix) {
			return true
		}
	}
	return false
}

// isTrigger reports whether a publishDiagnostics message is about a reload
// trigger, which the editor has no use for.
func (p *proxy) isTrigger(params json.RawMessage) bool {
	var v struct {
		URI string `json:"uri"`
	}
	if json.Unmarshal(params, &v) != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.triggers[pathFromURI(v.URI)]
}

// changeFolders handles workspace/didChangeWorkspaceFolders: it passes the
// notification on, and brings gopls up to date with the .goty files of the
// folders.
func (p *proxy) changeFolders(body []byte, params json.RawMessage) error {
	var v struct {
		Event struct {
			Added, Removed []json.RawMessage
		} `json:"event"`
	}
	if err := json.Unmarshal(params, &v); err != nil {
		return p.server.write(body)
	}
	type workspaceFolder struct {
		URI  string `json:"uri"`
		Name string `json:"name"`
	}
	var removed []string // roots of the removed folders
	for _, raw := range v.Event.Removed {
		var f workspaceFolder
		json.Unmarshal(raw, &f)
		dir := pathFromURI(f.URI)
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		if i := slices.IndexFunc(p.folders, func(f folder) bool { return f.path == dir }); i >= 0 {
			removed = append(removed, p.folders[i].roots...)
			p.folders = slices.Delete(p.folders, i, i+1)
		}
	}
	// A folder the workspace already has stays out of the event: gopls
	// would skip it if it noticed, but it looks for it in a cache of the
	// views of files that a reload empties, and then it starts a work it
	// never ends. goty-lsp says what gopls would.
	var added []folder
	forward := make([]json.RawMessage, 0, len(v.Event.Added))
	for _, raw := range v.Event.Added {
		var f workspaceFolder
		json.Unmarshal(raw, &f)
		dir := pathFromURI(f.URI)
		if dir == "" {
			forward = append(forward, raw) // gopls says what is wrong
			continue
		}
		dir = filepath.Clean(dir)
		if slices.ContainsFunc(p.folders, func(f folder) bool { return f.path == dir }) ||
			slices.ContainsFunc(added, func(f folder) bool { return f.path == dir }) {
			msg := fmt.Sprintf("skip adding the already added folder %q - its view has been created before", f.Name)
			if err := p.client.writeJSON(notification("window/logMessage", map[string]any{"type": 2, "message": msg})); err != nil {
				return err
			}
			continue
		}
		added = append(added, p.newFolder(dir, f.URI, f.Name))
		forward = append(forward, raw)
	}
	if len(forward) < len(v.Event.Added) {
		var err error
		body, err = json.Marshal(notification("workspace/didChangeWorkspaceFolders", map[string]any{
			"event": map[string]any{"added": forward, "removed": v.Event.Removed},
		}))
		if err != nil {
			return err
		}
	}
	p.folders = append(p.folders, added...)
	paths := p.scanFolders(added)
	p.expectLoad(len(paths) > 0) // see the "initialized" case of fromClient
	if err := p.server.write(body); err != nil {
		return err
	}
	for _, dir := range removed {
		if err := p.syncUnder(dir); err != nil {
			return err
		}
	}
	if err := p.openPaths(paths); err != nil {
		return err
	}
	if len(paths) == 0 {
		return nil
	}
	return p.reloadWorkspace(added, iwlTitle)
}

// syncUnder brings gopls up to date with the documents under dir.
func (p *proxy) syncUnder(dir string) error {
	p.mu.Lock()
	var under []*document
	for path, d := range p.docs {
		if inDir(path, dir) {
			under = append(under, d)
		}
	}
	p.mu.Unlock()
	for _, d := range under {
		if err := p.reload(d.goty); err != nil {
			return err
		}
	}
	return nil
}

// inWorkspace reports whether path is a .goty file in a workspace folder
// that go would consider: not in testdata, vendor or a directory whose name
// starts with "." or "_".
func (p *proxy) inWorkspace(path string) bool {
	if !isGotyName(filepath.Base(path)) {
		return false
	}
	for _, f := range p.folders {
		for _, root := range f.roots {
			if !inDir(path, root) {
				continue
			}
			rel, _ := filepath.Rel(root, path)
			parts := strings.Split(filepath.ToSlash(rel), "/")
			if !slices.ContainsFunc(parts[:len(parts)-1], skippedDir) {
				return true
			}
		}
	}
	return false
}

// doc returns the document for the .goty file at path, creating it.
func (p *proxy) doc(path string) *document {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.docs[path]
	if d == nil {
		d = &document{goty: path, goPath: strings.TrimSuffix(path, ".goty") + ".go"}
		p.docs[path] = d
		p.virtual[d.goPath] = d
		p.hasDocs.Store(true)
	}
	return d
}

// reload reads the .goty file at path again from disk and brings gopls up
// to date with it.
func (p *proxy) reload(path string) error {
	p.mu.Lock()
	d := p.docs[path]
	p.mu.Unlock()
	if d == nil && !p.inWorkspace(path) {
		return nil
	}
	text, err := os.ReadFile(path)
	if d == nil {
		if err != nil {
			return nil
		}
		d = p.doc(path)
	}
	d.onDisk = err == nil
	if !d.open && d.onDisk {
		d.text = text
	}
	_, err = p.sync(d, "", false)
	return err
}

// sync brings gopls and the editor up to date with the state of d.
//
// gopls has the virtual file open while the .goty file exists, in the
// editor or on disk, and it is open in the editor or is part of the
// workspace, unless a real .go file has the virtual file's name. In that
// case the editor shows an error on the .goty file instead.
//
// If label is not "", sync handles an editor notification: it sends gopls
// a notification even if nothing changed, and labels the diagnosis after it
// as label, the diagnosis the editor's notification would cause. It reports
// whether it did: it does not when gopls has no virtual file for d. Its
// other notifications are its own. If reopen is set, the first notification
// is a didOpen even if gopls has the file open.
func (p *proxy) sync(d *document, label string, reopen bool) (labeled bool, err error) {
	own := func() string {
		l := label
		label = ""
		return l
	}
	_, statErr := os.Lstat(d.goPath)
	realGo := statErr == nil
	if realGo != d.realGo {
		if realGo && d.inGopls {
			// Close the virtual file before messages about the real
			// file stop being renamed.
			if err := p.closeVirtual(d, ""); err != nil {
				return false, err
			}
		}
		p.mu.Lock()
		d.realGo = realGo
		p.mu.Unlock()
	}

	live := d.open || d.onDisk
	if show := live && realGo; show != d.diagShow {
		d.diagShow = show
		var diags []diagnostic
		if show {
			diags = append(diags, diagnostic{
				Severity: 1,
				Source:   "goty",
				Message:  fmt.Sprintf("both %s and %s exist; remove one of them", filepath.Base(d.goty), filepath.Base(d.goPath)),
			})
		}
		if err := p.publishDiagnostics(d, diags); err != nil {
			return false, err
		}
	}

	if !live || realGo || !d.open && !p.inWorkspace(d.goty) {
		if d.inGopls {
			l := own()
			return l != "", p.closeVirtual(d, l)
		}
		return false, nil
	}
	goText := d.goText
	if res, err := transpile.Translate(d.goty, d.text, transpile.Editor); err != nil {
		// gopls keeps the last translation.
		fmt.Fprintf(p.log, "goty-lsp: %v\n", err)
	} else {
		goText = res.Go
	}
	uri := uriFromPath(d.goPath)
	if !d.inGopls || reopen {
		d.inGopls, d.goText = true, goText
		l := own()
		return l != "", p.notifyServer("textDocument/didOpen", l, map[string]any{
			"textDocument": map[string]any{"uri": uri, "languageId": "go", "version": d.version, "text": string(goText)},
		})
	}
	if label == "" && bytes.Equal(goText, d.goText) {
		return false, nil // nothing for gopls
	}
	p.mu.Lock()
	enc := p.enc
	p.mu.Unlock()
	change := contentDiff(d.goText, goText, enc)
	d.goText = goText
	l := own()
	return l != "", p.notifyServer("textDocument/didChange", l, map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": d.version},
		"contentChanges": []contentChange{change},
	})
}

func (p *proxy) closeVirtual(d *document, label string) error {
	d.inGopls, d.goText = false, nil
	if err := p.notifyServer("textDocument/didClose", label, map[string]any{
		"textDocument": map[string]any{"uri": uriFromPath(d.goPath)},
	}); err != nil {
		return err
	}
	return p.closeTrigger()
}

// notifyServer sends gopls a notification. Unless label is set, the
// diagnosis that follows is goty-lsp's own.
func (p *proxy) notifyServer(method, label string, params any) error {
	body, err := json.Marshal(notification(method, params))
	if err != nil {
		return err
	}
	if label == "" {
		label = ownWork + diagnosisTitles[method]
	}
	p.expectWork(method, label)
	return p.server.write(body)
}

type diagnostic struct {
	Range    textRange `json:"range"`
	Severity int       `json:"severity"`
	Source   string    `json:"source"`
	Message  string    `json:"message"`
}

// publishDiagnostics sends the editor goty-lsp's own diagnostics for a .goty
// file that gopls does not see.
func (p *proxy) publishDiagnostics(d *document, diags []diagnostic) error {
	if diags == nil {
		diags = []diagnostic{}
	}
	uri := d.clientURI
	if uri == "" {
		uri = uriFromPath(d.goty)
	}
	return p.client.writeJSON(notification("textDocument/publishDiagnostics", map[string]any{
		"uri":         uri,
		"diagnostics": diags,
	}))
}

// gotyDocument returns the URI in params.textDocument.uri if it names a
// .goty file.
func gotyDocument(params json.RawMessage) (uri string) {
	var v struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	if json.Unmarshal(params, &v) != nil || !strings.HasSuffix(pathFromURI(v.TextDocument.URI), ".goty") {
		return ""
	}
	return v.TextDocument.URI
}

func (p *proxy) didOpen(params json.RawMessage) (forward bool, err error) {
	uri := gotyDocument(params)
	if uri == "" {
		return true, nil
	}
	var v struct {
		TextDocument struct {
			Version int32  `json:"version"`
			Text    string `json:"text"`
		} `json:"textDocument"`
	}
	if err := json.Unmarshal(params, &v); err != nil {
		return false, nil
	}
	d := p.doc(pathFromURI(uri))
	p.mu.Lock()
	d.clientURI = uri
	p.mu.Unlock()
	d.open = true
	d.text = []byte(v.TextDocument.Text)
	d.version = v.TextDocument.Version
	labeled, err := p.sync(d, diagnosisTitles["textDocument/didOpen"], true)
	return !labeled, err
}

func (p *proxy) didChange(params json.RawMessage) (forward bool, err error) {
	uri := gotyDocument(params)
	if uri == "" {
		return true, nil
	}
	var v struct {
		TextDocument struct {
			Version int32 `json:"version"`
		} `json:"textDocument"`
		ContentChanges []contentChange `json:"contentChanges"`
	}
	if err := json.Unmarshal(params, &v); err != nil {
		return false, nil
	}
	p.mu.Lock()
	d := p.docs[pathFromURI(uri)]
	enc := p.enc
	p.mu.Unlock()
	if d == nil || !d.open {
		return true, nil
	}
	text, err := applyChanges(d.text, v.ContentChanges, enc)
	if err != nil {
		return false, err
	}
	d.text = text
	d.version = v.TextDocument.Version
	labeled, err := p.sync(d, diagnosisTitles["textDocument/didChange"], false)
	return !labeled, err
}

func (p *proxy) didClose(params json.RawMessage) (forward bool, err error) {
	uri := gotyDocument(params)
	if uri == "" {
		return true, nil
	}
	p.mu.Lock()
	d := p.docs[pathFromURI(uri)]
	p.mu.Unlock()
	if d == nil {
		return true, nil
	}
	// gopls goes back to the file on disk, as it does for a .go file: the
	// virtual file's content becomes the translation of the .goty file on
	// disk. The virtual file stays open in gopls if it is part of the
	// workspace.
	text, readErr := os.ReadFile(d.goty)
	p.mu.Lock()
	d.clientURI = ""
	p.mu.Unlock()
	d.open = false
	d.version = 0
	d.onDisk = readErr == nil
	if d.onDisk {
		d.text = text
	}
	labeled, err := p.sync(d, diagnosisTitles["textDocument/didClose"], false)
	return !labeled, err
}

// didSave handles the editor saving a .goty file. gopls must keep the
// virtual file unsaved, as it is not on disk: gopls gives go list only
// unsaved files. It gets an empty change instead, whose diagnosis the
// editor sees as the diagnosis after saving.
func (p *proxy) didSave(params json.RawMessage) (forward bool, err error) {
	uri := gotyDocument(params)
	if uri == "" {
		return true, nil
	}
	p.mu.Lock()
	d := p.docs[pathFromURI(uri)]
	p.mu.Unlock()
	if d == nil {
		return true, nil
	}
	labeled, err := p.sync(d, diagnosisTitles["textDocument/didSave"], false)
	return !labeled, err
}

// didChangeWatchedFiles updates gopls's virtual files after .goty files
// change on disk, before the notification goes on to gopls with the names
// of virtual files. A .go file created or deleted next to a .goty file
// starts or ends a conflict.
func (p *proxy) didChangeWatchedFiles(params json.RawMessage) error {
	var v struct {
		Changes []struct {
			URI  string `json:"uri"`
			Type int    `json:"type"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(params, &v); err != nil {
		return nil
	}
	const created, deleted = 1, 3
	var goFiles, dirs []string
	for _, e := range v.Changes {
		path := pathFromURI(e.URI)
		switch {
		case strings.HasSuffix(path, ".goty"):
			if err := p.reload(path); err != nil {
				return err
			}
		case strings.HasSuffix(path, ".go"):
			goFiles = append(goFiles, path)
		case e.Type == created || e.Type == deleted:
			// A directory may come or go with .goty files in it and no
			// events for them.
			dirs = append(dirs, path)
		}
	}
	for _, path := range goFiles {
		p.mu.Lock()
		d := p.docs[strings.TrimSuffix(path, ".go")+".goty"]
		p.mu.Unlock()
		if d != nil {
			if _, err := p.sync(d, "", false); err != nil {
				return err
			}
		}
	}
	for _, path := range dirs {
		if err := p.syncUnder(path); err != nil {
			return err
		}
		if fi, err := os.Stat(path); err == nil && fi.IsDir() {
			if err := p.openPaths(p.scanDirs([]string{path})); err != nil {
				return err
			}
		}
	}
	return nil
}

// skippedDir reports whether go ignores a directory with this name.
func skippedDir(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "vendor"
}

// isGotyName reports whether name is a .goty file go would consider.
func isGotyName(name string) bool {
	return strings.HasSuffix(name, ".goty") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_")
}

func inDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

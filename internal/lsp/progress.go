package lsp

import (
	"encoding/json"
	"strings"
)

// gopls reports, as work-done progress, the diagnosis that follows each
// notification that changes files, when the editor asks for verbose
// progress (gopls's tests do, to know when gopls is done with a change).
// The title of the work names the kind of notification:
var diagnosisTitles = map[string]string{
	"textDocument/didOpen":            "diagnosing opened files",
	"textDocument/didChange":          "diagnosing changed files",
	"textDocument/didSave":            "diagnosing saved files",
	"textDocument/didClose":           "diagnosing close files",
	"workspace/didChangeWatchedFiles": "diagnosing files changed on disk",
}

// iwlTitle is the title of the diagnosis that follows gopls's loading of
// new workspace folders.
const iwlTitle = "diagnosing initial workspace load"

// ownWork is the prefix of the titles of the diagnoses that follow goty-lsp's
// own notifications, which no editor notification caused.
const ownWork = "goty-lsp: "

// expectWork records, before goty-lsp sends gopls a notification with this
// method, how the editor must see the title of the diagnosis that follows:
// as label, or with the title gopls gives it if label is "". gopls starts
// these works in the order it gets the notifications.
func (p *proxy) expectWork(method, label string) {
	title := diagnosisTitles[method]
	if title == "" {
		return
	}
	if label == "" {
		label = title
	}
	p.expectTitle(title, label)
}

// expectLoad records how the editor must see the diagnosis after gopls
// loads the folders of an initialized or didChangeWorkspaceFolders
// notification: as goty-lsp's if goty-lsp will load them again for their
// .goty files.
func (p *proxy) expectLoad(reload bool) {
	label := iwlTitle
	if reload {
		label = ownWork + iwlTitle
	}
	p.expectTitle(iwlTitle, label)
}

// expectTitle records how the editor must see the title of the next
// diagnosis gopls starts with this title: as label.
func (p *proxy) expectTitle(title, label string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.verboseWork {
		p.works[title] = append(p.works[title], label)
	}
}

// relabelWork returns the $/progress message body with the title the editor
// must see, if it begins a diagnosis that follows a notification of
// goty-lsp's.
func (p *proxy) relabelWork(body []byte, params json.RawMessage) []byte {
	var v struct {
		Token any `json:"token"`
		Value struct {
			Kind  string `json:"kind"`
			Title string `json:"title"`
		} `json:"value"`
	}
	if json.Unmarshal(params, &v) != nil || v.Value.Kind != "begin" || !strings.HasPrefix(v.Value.Title, "diagnosing ") {
		return body
	}
	p.mu.Lock()
	labels := p.works[v.Value.Title]
	if len(labels) == 0 {
		p.mu.Unlock()
		return body
	}
	label := labels[0]
	p.works[v.Value.Title] = labels[1:]
	p.mu.Unlock()
	if label == v.Value.Title {
		return body
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	if params, ok := m["params"].(map[string]any); ok {
		if value, ok := params["value"].(map[string]any); ok {
			value["title"] = label
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

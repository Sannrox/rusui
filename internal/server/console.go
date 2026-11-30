package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/sannrox/rusui/internal/env"
	"github.com/sannrox/rusui/internal/store"
)

const (
	consoleCookie  = "rusui_op"
	consoleFileCap = 256 << 10
	consolePollMs  = 200
)

var consoleTmpl = template.Must(template.New("console").Parse(consoleHTML))

const consoleHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
body{font:16px/1.4 system-ui,sans-serif;max-width:72rem;margin:1rem auto;padding:0 1rem}
:focus{outline:2px solid #222;outline-offset:2px}
.skip{position:absolute;left:-999px} .skip:focus{left:1rem;top:1rem;background:#fff}
pre{white-space:pre-wrap;word-break:break-word;background:#f6f6f6;padding:.75rem}
nav a{margin-right:1rem}
.muted{color:#555}
</style>
</head>
<body>
<a class="skip" href="#main">Skip to content</a>
<nav aria-label="Console">
<a href="/console/sessions">Sessions</a>
<a href="/console/approvals">Approvals</a>
<a href="/console/environments">Environments</a>
<a href="/console/runners">Runners</a>
<a href="/console/receipts">Receipts</a>
<a href="/console/budgets">Budgets</a>
<a href="/console/health">Health</a>
{{if .Authed}}<form method="post" action="/console/logout" style="display:inline"><input type="hidden" name="csrf" value="{{.CSRF}}"><button type="submit">Log out</button></form>{{end}}
</nav>
<main id="main">
{{if eq .View "signin"}}
<h1>Sign in</h1>
<form method="post" action="/console/signin">
<label for="token">Operator token</label>
<input id="token" name="token" type="password" autocomplete="current-password" required>
<button type="submit">Sign in</button>
</form>
{{if .Err}}<p role="alert">{{.Err}}</p>{{end}}
{{else if eq .View "sessions"}}
<h1>Sessions</h1>
{{if not .Sessions}}<p class="muted">No sessions.</p>{{end}}
<ul>
{{range .Sessions}}
<li><a href="/console/sessions/{{.ID}}">#{{.ID}} {{.Project}} {{.Kind}}</a>
— {{.State}}{{if .TurnState}} / {{.TurnState}}{{end}} · environment {{.EnvironmentState}}{{if .Reason}} — {{.Reason}}{{end}}</li>
{{end}}
</ul>
{{else if eq .View "session"}}
<h1>Session {{.Sess.ID}}</h1>
<p>Project {{.Sess.Project}} · {{.Sess.Kind}} · {{.Sess.State}} · environment {{.Sess.EnvironmentState}}{{if .Sess.ExecutionMode}} · {{.Sess.ExecutionMode}}{{end}}{{if .Sess.Act}} · act {{.Sess.Act}}{{end}}{{if .Tools}} · tools {{range $i, $t := .Tools}}{{if $i}}, {{end}}{{$t}}{{end}}{{end}}{{if .TurnState}} · turn {{.TurnState}}{{end}}</p>
{{if .Notice}}<p role="status">{{.Notice}}</p>{{end}}
{{if .ProcessReceipts}}<h2>Local process activity</h2><ul>{{range .ProcessReceipts}}<li>{{.CreatedAt.Format "2006-01-02 15:04:05 MST"}}{{if .ProcessGeneration}} process {{.ProcessGeneration}}{{end}}{{if .AttachGeneration}} attach {{.AttachGeneration}}{{end}} {{.Kind}} {{.State}}</li>{{end}}</ul>{{end}}
{{if .EnvironmentReceipts}}<h2>Environment activity</h2><ul>{{range .EnvironmentReceipts}}<li>{{.CreatedAt.Format "2006-01-02 15:04:05 MST"}} {{.Kind}} {{.State}}{{if .Detail}} — {{.Detail}}{{end}}</li>{{end}}</ul>{{end}}
<h2>Services</h2>
{{if .ServicesError}}<p role="alert">{{.ServicesError}}</p>{{else if not .Services}}<p class="muted">No declared services.</p>{{else}}<ul>{{range .Services}}<li>{{.Name}}{{if .Port}} :{{.Port}}{{end}} {{.State}}</li>{{end}}</ul>{{end}}
<h2>Environment output</h2>
{{if not .Captures}}<p class="muted">No setup, resume, or service output.</p>{{end}}
{{range .Captures}}<h3>{{.Kind}}{{if .Name}} {{.Name}}{{end}}</h3>
<p>{{.RecordedAt.Format "2006-01-02 15:04:05 MST"}}{{if .Failed}} · failed{{end}}{{if .Truncated}} · truncated to the last 1 MiB{{end}}
· <code>rusui envlog -kind {{.Kind}}{{if .Name}} -name {{.Name}}{{end}} {{$.Sess.ID}}</code></p>
{{end}}
<p>{{.Sess.Prompt}}</p>
<form method="post" action="/console/sessions/{{.Sess.ID}}/prompt">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label for="prompt">Prompt</label>
<textarea id="prompt" name="prompt" rows="4" required></textarea>
<button type="submit" name="mode" value="follow_up">Queue follow-up</button>
<button type="submit" name="mode" value="steer">Steer running turn</button>
</form>
<p><a href="/console/sessions/{{.Sess.ID}}/terminal">Terminal</a></p>
<form method="post" action="/console/sessions/{{.Sess.ID}}/preview">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label for="port">Preview port</label>
<input id="port" name="port" type="number" min="1024" max="65535" required>
<button type="submit">Mint preview grant</button>
</form>
{{if .Reason}}<p>Blocked/failed: {{.Reason}}</p>{{end}}
{{if .Artifact}}<p>Artifact {{.Artifact}}</p>{{end}}
{{if .HistoryUnavailable}}<p role="status">Transcript history unavailable.</p>{{end}}
<h2>Transcript</h2>
<div id="transcript" hx-ext="sse" sse-connect="/console/sessions/{{.Sess.ID}}/events" sse-swap="message">
{{range .Entries}}<article id="e-{{.ID}}"><h3>{{.Kind}}</h3><pre>{{.Body}}</pre></article>{{end}}
</div>
<h2>Files</h2>
<form method="post" action="/console/sessions/{{.Sess.ID}}/files" enctype="multipart/form-data">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label for="upload-path">Workspace path</label>
<input id="upload-path" name="path" required>
<label for="upload-file">File</label>
<input id="upload-file" name="file" type="file" required>
<button type="submit">Upload</button>
</form>
<p class="muted">32 MiB cap. Binary files are stored as bytes and are not rendered as HTML.</p>
{{if .FilesErr}}<p>{{.FilesErr}}</p>{{else if not .Files}}<p class="muted">No files in workspace.</p>{{else}}
<ul>{{range .Files}}<li><a href="/console/sessions/{{$.Sess.ID}}/files?path={{.Enc}}">{{.Name}}</a>
 · <a href="/console/sessions/{{$.Sess.ID}}/files?path={{.Enc}}&amp;view=diff">diff</a></li>{{end}}</ul>
{{end}}
<script>
(function(){
  var el=document.getElementById("transcript");
  if(!el||!el.getAttribute("sse-connect"))return;
  var seen={}; el.querySelectorAll("article").forEach(function(a){seen[a.id]=1});
  function connect(){
    var es=new EventSource(el.getAttribute("sse-connect"));
    es.onmessage=function(ev){
      var t=document.createElement("template"); t.innerHTML=ev.data;
      var n=t.content.firstElementChild; if(!n||seen[n.id])return;
      seen[n.id]=1; el.appendChild(n);
    };
    es.onerror=function(){ es.close(); setTimeout(connect,500); };
  }
  connect();
})();
</script>
{{else if eq .View "file"}}
<h1>{{.FileName}}</h1>
<p><a href="/console/sessions/{{.Sess.ID}}">Back to session</a></p>
{{if .FileState}}<p>{{.FileState}}</p>{{else}}<pre>{{.FileBody}}</pre>{{end}}
{{else if eq .View "approvals"}}
<h1>Approvals</h1>
{{if .Notice}}<p role="status">{{.Notice}}</p>{{end}}
{{if not .Approvals}}<p class="muted">No pending approvals.</p>{{end}}
<ul>
{{range .Approvals}}
<li>
<p><a href="/console/sessions/{{.SessionID}}">session {{.SessionID}}</a> · {{.Repo}}#{{.Item}} · {{.Reason}}</p>
<pre>{{.Body}}</pre>
<p class="muted">scope {{.Scope}} · expiry {{.Expiry}}</p>
<form method="post" action="/console/approvals/{{.ID}}">
<input type="hidden" name="csrf" value="{{$.CSRF}}">
<button name="decision" value="allow" type="submit">Allow</button>
<button name="decision" value="deny" type="submit">Deny</button>
</form>
</li>
{{end}}
</ul>
{{else if eq .View "terminal"}}
<h1>Terminal session {{.Sess.ID}}</h1>
<p>Environment {{.TermHandle}} · {{.TermDriver}} · {{.TermState}}</p>
{{if .Notice}}<p role="status">{{.Notice}}</p>{{end}}
{{if .TermWrite}}<p>Write lease generation {{.TermGen}}</p>{{else}}<p class="muted">Observer (no write lease)</p>{{end}}
<div id="terminal" data-xterm="1" data-output="/console/sessions/{{.Sess.ID}}/terminal/output" data-input="/console/sessions/{{.Sess.ID}}/terminal/input" data-gen="{{.TermGen}}" data-write="{{.TermWrite}}">
<pre id="term-out" aria-live="polite"></pre>
</div>
{{if .TermWrite}}
<form method="post" action="/console/sessions/{{.Sess.ID}}/terminal/input">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="generation" value="{{.TermGen}}">
<label for="cmd">Input</label>
<input id="cmd" name="data" type="text" autocomplete="off">
<button type="submit">Send</button>
</form>
<form method="post" action="/console/sessions/{{.Sess.ID}}/terminal/revoke">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="generation" value="{{.TermGen}}">
<button type="submit">Release write</button>
</form>
{{else}}
<form method="post" action="/console/sessions/{{.Sess.ID}}/terminal/lease">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<button type="submit">Acquire write</button>
</form>
{{end}}
<script>
(function(){
  var el=document.getElementById("terminal"); if(!el) return;
  var out=document.getElementById("term-out");
  var es=new EventSource(el.getAttribute("data-output"));
  es.onmessage=function(ev){ out.textContent += ev.data; };
  es.onerror=function(){ es.close(); setTimeout(function(){ location.reload(); }, 800); };
})();
</script>
{{else if eq .View "table"}}
<h1>{{.Heading}}</h1>
{{if .Notice}}<p class="muted">{{.Notice}}</p>{{end}}
{{if not .Rows}}<p class="muted">None.</p>{{else}}
<table><thead><tr>{{range .Head}}<th>{{.}}</th>{{end}}</tr></thead>
<tbody>{{range .Rows}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>{{end}}</tbody></table>
{{end}}
{{end}}
</main>
</body></html>`

type consolePage struct {
	Title               string
	View                string
	Authed              bool
	CSRF                string
	Err                 string
	Sessions            []consoleSess
	Sess                *store.Session
	EnvironmentReceipts []store.EnvironmentReceipt
	ProcessReceipts     []store.ProcessReceipt
	Captures            []store.EnvironmentCapture
	Services            []store.EnvironmentService
	ServicesError       string
	TurnState           string
	Reason              string
	Artifact            string
	HistoryUnavailable  bool
	Entries             []consoleEntry
	Files               []consoleFile
	FilesErr            string
	FileName            string
	FileBody            string
	FileState           string
	Approvals           []consoleApproval
	Notice              string
	Heading             string
	Head                []string
	Rows                [][]string
	TermHandle          string
	TermDriver          string
	TermState           string
	TermWrite           bool
	TermGen             int
	Tools               []string
}

type consoleApproval struct {
	ID        string
	SessionID int64
	Repo      string
	Item      int
	Reason    string
	Body      string
	Scope     string
	Expiry    string
}

type consoleSess struct {
	ID               int64
	Project          string
	Kind             string
	State            string
	EnvironmentState string
	TurnState        string
	Reason           string
}

type consoleEntry struct {
	ID   string
	Kind string
	Body string
}

type consoleFile struct {
	Name string
	Enc  string
}

func (s *Server) consoleEnabled() bool {
	return s.OperatorTok != "" && s.OperatorTok != s.WorkerSec
}

func (s *Server) consoleCookieValue() string {
	mac := hmac.New(sha256.New, []byte(s.OperatorTok))
	mac.Write([]byte("console-v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) consoleCSRF() string {
	mac := hmac.New(sha256.New, []byte(s.OperatorTok))
	mac.Write([]byte("csrf-v1"))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func loopbackReq(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) consoleAuthed(r *http.Request) bool {
	if !s.consoleEnabled() {
		return false
	}
	if s.OperatorBrowserOK(r) {
		return true
	}
	c, err := r.Cookie(consoleCookie)
	if err != nil {
		return false
	}
	want := s.consoleCookieValue()
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(want)) == 1
}

func (s *Server) consoleGate(w http.ResponseWriter, r *http.Request) bool {
	if !s.consoleEnabled() {
		http.NotFound(w, r)
		return false
	}
	if r.TLS == nil && !loopbackReq(r) {
		http.Error(w, "console requires loopback or TLS", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) consoleSignIn(w http.ResponseWriter, r *http.Request) {
	if !s.consoleGate(w, r) {
		return
	}
	if r.Method == http.MethodGet {
		if s.consoleAuthed(r) {
			http.Redirect(w, r, "/console/sessions", http.StatusSeeOther)
			return
		}
		s.renderConsole(w, consolePage{Title: "Sign in", View: "signin"})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "form", 400)
		return
	}
	tok := r.FormValue("token")
	if subtle.ConstantTimeCompare([]byte(tok), []byte(s.OperatorTok)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		s.renderConsole(w, consolePage{Title: "Sign in", View: "signin", Err: "denied"})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     consoleCookie,
		Value:    s.consoleCookieValue(),
		Path:     "/console",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
	})
	http.Redirect(w, r, "/console/sessions", http.StatusSeeOther)
}

func (s *Server) consoleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.consoleGate(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil || r.FormValue("csrf") != s.consoleCSRF() {
		http.Error(w, "csrf", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: consoleCookie, Value: "", Path: "/console", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/console/signin", http.StatusSeeOther)
}

func (s *Server) consoleSessions(w http.ResponseWriter, r *http.Request) {
	if !s.consoleGate(w, r) {
		return
	}
	if !s.consoleAuthed(r) {
		http.Redirect(w, r, "/console/signin", http.StatusSeeOther)
		return
	}
	list, err := store.ListSessionsFilter(s.Eng.Store, store.SessionListFilter{Tenant: store.DefaultTenantID, Limit: 50})
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	out := make([]consoleSess, 0, len(list))
	for _, sess := range list {
		cs := consoleSess{ID: sess.ID, Project: sess.Project, Kind: sess.Kind, State: sess.State, EnvironmentState: sess.EnvironmentState}
		turns, _ := store.ListTurnsForSession(s.Eng.Store, sess.ID)
		if len(turns) > 0 {
			cs.TurnState = turns[len(turns)-1].State
			if cs.TurnState == "failed" {
				cs.Reason = "turn failed"
			}
		}
		out = append(out, cs)
	}
	s.renderConsole(w, consolePage{Title: "Sessions", View: "sessions", Authed: true, CSRF: s.consoleCSRF(), Sessions: out})
}

func (s *Server) consoleSession(w http.ResponseWriter, r *http.Request) {
	if !s.consoleGate(w, r) {
		return
	}
	if !s.consoleAuthed(r) {
		http.Redirect(w, r, "/console/signin", http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id", 400)
		return
	}
	page, err := s.sessionPage(r, id)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	page.Authed = true
	page.CSRF = s.consoleCSRF()
	page.Notice = r.URL.Query().Get("notice")
	s.renderConsole(w, page)
}

func (s *Server) consolePrompt(w http.ResponseWriter, r *http.Request) {
	if !s.consoleRequire(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil || r.FormValue("csrf") != s.consoleCSRF() {
		http.Error(w, "csrf", http.StatusForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id", http.StatusBadRequest)
		return
	}
	if _, err := s.visibleSession(r, id); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	prompt := strings.TrimSpace(r.FormValue("prompt"))
	if prompt != "" {
		if _, ok := s.wakeForOperator(w, id, "operator prompt"); !ok {
			return
		}
	}
	var notice string
	actor := s.receiptActor(r)
	switch r.FormValue("mode") {
	case "follow_up":
		_, _, err = s.Eng.PromptFollowUpFilesActor(id, prompt, nil, actor)
		notice = "Follow-up queued."
	case "steer":
		var live bool
		_, _, live, err = s.Eng.PromptSteerActor(id, prompt, actor)
		notice = "No live turn; prompt queued as a follow-up."
		if live {
			notice = "Steer queued for the running turn."
		}
	default:
		http.Error(w, "mode", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, "/console/sessions/"+strconv.FormatInt(id, 10)+"?notice="+url.QueryEscape(notice), http.StatusSeeOther)
}

func (s *Server) sessionPage(r *http.Request, id int64) (consolePage, error) {
	sess, err := s.visibleSession(r, id)
	if err != nil {
		return consolePage{}, err
	}
	page := consolePage{Title: fmt.Sprintf("Session %d", id), View: "session", Sess: sess}
	if names, err := store.SessionToolGrantNames(s.Eng.Store, id); err == nil {
		page.Tools = store.SpaceToolSet(sess.ExecutionMode, names)
	}
	page.EnvironmentReceipts, err = store.ListEnvironmentReceipts(s.Eng.Store, id)
	if err != nil {
		page.HistoryUnavailable = true
	}
	page.ProcessReceipts, err = store.ListProcessReceipts(s.Eng.Store, id)
	if err != nil {
		page.HistoryUnavailable = true
	}
	page.Captures, err = store.ListSessionCaptures(s.Eng.Store, id, store.CaptureListFilter{OmitBody: true})
	if err != nil {
		page.HistoryUnavailable = true
	}
	if svcSet, err := store.ListSessionServices(s.Eng.Store, id); err == nil {
		page.Services = svcSet.Services
		page.ServicesError = svcSet.ParseError
	}
	turns, err := store.ListTurnsForSession(s.Eng.Store, id)
	if err != nil {
		page.HistoryUnavailable = true
	} else if len(turns) > 0 {
		t := turns[len(turns)-1]
		page.TurnState = t.State
		if t.State == "failed" {
			page.Reason = "turn failed"
		}
		page.Artifact = fmt.Sprintf("turn %d rev %d", t.ID, t.ClaimedRevision)
	}
	acts, err := store.ListActionsForSession(s.Eng.Store, id)
	if err != nil {
		page.HistoryUnavailable = true
	} else {
		for _, a := range acts {
			page.Entries = append(page.Entries, consoleEntry{ID: a.ID, Kind: a.Type, Body: a.Body})
			if a.ReasonCode != "" && page.Reason == "" {
				page.Reason = a.ReasonCode
			}
		}
	}
	if hash, ok := store.LatestSessionItemHash(s.Eng.Store, id); ok {
		page.Artifact = hash
	}
	envRow, err := store.GetEnvironment(s.Eng.Store, sess.EnvironmentID)
	if err != nil || envRow.Handle == "" || envRow.State == store.EnvExpired {
		page.FilesErr = "workspace unavailable or expired"
		return page, nil
	}
	if machineRefused(envRow) {
		page.FilesErr = errMachineProfile.Error()
		return page, nil
	}
	if envRow.Driver == env.KindContainer {
		names, state := s.containerNames(envRow)
		if state != "" {
			page.FilesErr = state
			return page, nil
		}
		for _, name := range names {
			page.Files = append(page.Files, consoleFile{Name: name, Enc: template.URLQueryEscaper(name)})
		}
		return page, nil
	}
	if envRow.Driver != "" && envRow.Driver != "process" {
		page.FilesErr = "file inspection is not available for this environment"
		return page, nil
	}
	entries, err := os.ReadDir(envRow.Handle)
	if err != nil {
		page.FilesErr = "workspace missing"
		return page, nil
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		page.Files = append(page.Files, consoleFile{Name: name, Enc: template.URLQueryEscaper(name)})
	}
	return page, nil
}

func (s *Server) consoleEvents(w http.ResponseWriter, r *http.Request) {
	if !s.consoleGate(w, r) || !s.consoleAuthed(r) {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id", 400)
		return
	}
	if _, err := s.visibleSession(r, id); err != nil {
		http.Error(w, "not found", 404)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "stream", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	seen := map[string]bool{}
	send := func() {
		acts, err := store.ListActionsForSession(s.Eng.Store, id)
		if err != nil {
			return
		}
		for _, a := range acts {
			if seen[a.ID] {
				continue
			}
			seen[a.ID] = true
			body := template.HTMLEscaper(a.Body)
			kind := template.HTMLEscaper(a.Type)
			aid := template.HTMLEscaper(a.ID)
			_, _ = fmt.Fprintf(w, "data: <article id=\"e-%s\"><h3>%s</h3><pre>%s</pre></article>\n\n", aid, kind, body)
			fl.Flush()
		}
	}
	send()
	tick := time.NewTicker(consolePollMs * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !s.sessionStillAllowed(r, id) {
				return
			}
			send()
		}
	}
}

func (s *Server) consoleFile(w http.ResponseWriter, r *http.Request) {
	if !s.consoleGate(w, r) {
		return
	}
	if !s.consoleAuthed(r) {
		http.Redirect(w, r, "/console/signin", http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id", 400)
		return
	}
	sess, err := s.visibleOwnedSession(r, id)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	rel := r.URL.Query().Get("path")
	clean, ok := safeRel(rel)
	if !ok {
		http.Error(w, "path", 400)
		return
	}
	page := consolePage{Title: clean, View: "file", Authed: true, CSRF: s.consoleCSRF(), Sess: sess, FileName: clean}
	envRow, err := store.GetEnvironment(s.Eng.Store, sess.EnvironmentID)
	handle, envState := "", ""
	if err == nil {
		handle, envState = envRow.Handle, envRow.State
	}
	body, state := s.inspectFile(envRow, handle, envState, rel, r.URL.Query().Get("view") == "diff")
	if state == "path" {
		http.Error(w, "path", 400)
		return
	}
	if state != "" {
		page.FileState = state
	} else {
		page.FileBody = body
	}
	s.renderConsole(w, page)
}

// containerNames lists a ready container workspace through the runtime.
// A sleeping guest is not woken to be listed.
func (s *Server) containerNames(envRow *store.Environment) ([]string, string) {
	if envRow.State != store.EnvReady {
		return nil, "workspace " + envRow.State
	}
	in, ok := s.containerInspector()
	if !ok {
		return nil, "workspace unavailable"
	}
	names, err := in.WorkspaceNames(envRow.Handle)
	if errors.Is(err, env.ErrWorkspaceReplaced) {
		return nil, env.FileRootReplaced
	}
	if err != nil {
		return nil, "workspace unavailable"
	}
	return names, ""
}

func (s *Server) containerInspector() (env.WorkspaceInspector, bool) {
	c, ok := s.Eng.Container.(env.Container)
	if !ok {
		return nil, false
	}
	return c.Inspector()
}

// inspectFile reads one workspace file from the environment's own
// driver: the host directory for a process workspace, the runtime for a
// container (#440). fileState is empty when body is the text or diff.
func (s *Server) inspectFile(envRow *store.Environment, handle, envState, rel string, asDiff bool) (string, string) {
	if machineRefused(envRow) {
		return "", errMachineProfile.Error()
	}
	if envRow == nil || envRow.Driver != env.KindContainer {
		return inspectWorkspaceFile(handle, envState, rel, asDiff)
	}
	clean, ok := safeRel(rel)
	if !ok || strings.Contains(clean, "/") {
		return "", "path"
	}
	if envRow.State != store.EnvReady {
		return "", "missing or " + envRow.State
	}
	in, ok := s.containerInspector()
	if !ok {
		return "", "missing"
	}
	b, state, err := in.WorkspaceFile(envRow.Handle, clean, consoleFileCap)
	if err != nil {
		return "", "missing"
	}
	if state == env.FilePathDenied {
		return "", "path"
	}
	if state != "" {
		return "", state
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return "", "binary"
	}
	if asDiff {
		return unifiedFromEmpty(clean, string(b)), ""
	}
	return string(b), ""
}

// inspectWorkspaceFile reads one workspace file the console can show.
// fileState is empty when body is the text or the unified diff.
func inspectWorkspaceFile(handle, envState, rel string, asDiff bool) (body, fileState string) {
	if handle == "" || envState == store.EnvExpired {
		return "", "missing or expired"
	}
	clean, ok := safeRel(rel)
	if !ok {
		return "", "path"
	}
	full := filepath.Join(handle, clean)
	base := filepath.Clean(handle)
	if full != base && !strings.HasPrefix(full, base+string(os.PathSeparator)) {
		return "", "path"
	}
	lst, err := os.Lstat(full)
	if err != nil {
		return "", "missing"
	}
	if !lst.Mode().IsRegular() {
		return "", "not a regular file"
	}
	fd, err := unix.Open(full, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", "not a regular file"
	}
	f := os.NewFile(uintptr(fd), clean)
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", "not a regular file"
	}
	if st.Size() > consoleFileCap {
		return "", "oversized"
	}
	b, err := io.ReadAll(io.LimitReader(f, consoleFileCap+1))
	if err != nil {
		return "", "missing"
	}
	if int64(len(b)) > consoleFileCap {
		return "", "oversized"
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return "", "binary"
	}
	if asDiff {
		return unifiedFromEmpty(clean, string(b)), ""
	}
	return string(b), ""
}

func safeRel(p string) (string, bool) {
	if p == "" || strings.Contains(p, "\\") {
		return "", false
	}
	clean := filepath.Clean("/" + p)
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func unifiedFromEmpty(name, body string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n", name)
	for line := range strings.SplitSeq(body, "\n") {
		b.WriteString("+")
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

func (s *Server) renderConsole(w http.ResponseWriter, p consolePage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; form-action 'self'")
	if err := consoleTmpl.Execute(w, p); err != nil {
		_, _ = io.WriteString(w, "template error")
	}
}

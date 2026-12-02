package signin

import (
	"bytes"
	"html/template"
	"net/http"
)

// The pages the sign-in listener shows the browser. Each is fixed text: it
// says whether the sign-in worked and nothing else, holds nothing from the
// request or from identity, and loads nothing. What went wrong is told in
// the terminal.

type pageKind int

const (
	pageSignedIn pageKind = iota
	pageCancelled
	pageFailed
	pageTaken // the sign-in address asked for a second time
)

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
</head>
<body>
<h1>{{.Title}}</h1>
<p>{{.Text}}</p>
</body>
</html>
`))

type pageText struct{ Title, Text string }

var pageTexts = map[pageKind]pageText{
	pageSignedIn:  {"Signed in to Gray", "You can close this tab and return to the terminal."},
	pageCancelled: {"Sign-in was cancelled", "Nothing was stored. You can close this tab; run gray login to try again."},
	pageFailed:    {"Sign-in failed", "Nothing was stored. You can close this tab; the terminal says what went wrong."},
	pageTaken: {"Sign-in cancelled for safety", "Something else on this machine asked for this sign-in too, " +
		"so it was cancelled for safety and nothing was kept. You can close this tab; run gray login again."},
}

// pages are the rendered pages, made once.
var pages = func() map[pageKind][]byte {
	out := map[pageKind][]byte{}
	for kind, text := range pageTexts {
		var b bytes.Buffer
		if err := pageTemplate.Execute(&b, text); err != nil {
			panic(err) // fixed text in a fixed template
		}
		out[kind] = b.Bytes()
	}
	return out
}()

// setPageHeaders gives every answer of the listener the headers that keep a
// browser from storing it, sending it on, framing it or running anything in
// it.
func setPageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
}

// writePage writes the result page, closing the connection after it.
func writePage(w http.ResponseWriter, kind pageKind) { writePageStatus(w, http.StatusOK, kind) }

// writePageStatus writes a page with status, closing the connection after
// it.
func writePageStatus(w http.ResponseWriter, status int, kind pageKind) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Connection", "close")
	w.WriteHeader(status)
	_, _ = w.Write(pages[kind])
}

// refuse answers a request the listener does not take, without saying why.
func refuse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte("Bad request\n"))
}

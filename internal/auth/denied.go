package auth

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"html/template"
	"net/http"
)

//go:embed denied.html
var deniedHTML string

var deniedTmpl = template.Must(template.New("denied").Parse(deniedHTML))

func renderDenied(w http.ResponseWriter, e *AccessDeniedError, logoutURL string) {
	view := struct {
		*AccessDeniedError
		LogoutURL string
	}{e, logoutURL}
	var buf bytes.Buffer
	if err := deniedTmpl.Execute(&buf, view); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "access denied: no role assigned"})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_, _ = buf.WriteTo(w)
}

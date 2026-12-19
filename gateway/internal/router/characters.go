package router

import (
	"gateway/internal/roster"
	"io"
	"net/http"
)

func characterCatalog(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if !decodePost(w, r, &in) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, roster.JSON())
}

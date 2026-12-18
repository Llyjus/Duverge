package httpidempotency

import (
	"net/http"
	"time"

	core "gateway/internal/service/httpidempotency"
)

func Execute(
	w http.ResponseWriter,
	r *http.Request,
	coordinator *core.Coordinator,
	scope, operation string,
	payload any,
	retention time.Duration,
	generate core.GenerateMessageID,
	operationCall core.Execute,
	mapError core.MapError,
) {
	if r.Header.Get("Idempotency-Key") != "" && coordinator == nil {
		core.Write(w, core.Response{Status: http.StatusServiceUnavailable, ContentType: "text/plain; charset=utf-8", Body: []byte("Idempotency service unavailable\n")})
		return
	}
	if coordinator == nil {
		coordinator = core.NewCoordinator(nil)
	}
	payloadHash, err := core.PayloadHash(r.Method, r.URL.Path, operation, payload)
	if err != nil {
		core.Write(w, core.Response{Status: http.StatusBadRequest, ContentType: "text/plain; charset=utf-8", Body: []byte("Invalid request body\n")})
		return
	}
	response := coordinator.Do(
		r.Context(),
		scope,
		r.Header.Get("Idempotency-Key"),
		payloadHash,
		retention,
		generate,
		operationCall,
		mapError,
	)
	core.Write(w, response)
}

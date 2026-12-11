package infrainfoserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	infraoperator "github.com/pushwoosh/infra/operator"
)

func TestHandle(t *testing.T) {
	s := NewInfo(DefaultConfig(), &infraoperator.Operator{}, BuildParams{AppName: "app"})
	s.Handle("/extra", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	for path, want := range map[string]int{
		"/extra":   http.StatusTeapot,
		"/release": http.StatusOK,
		"/healthz": http.StatusOK,
	} {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s: got %d, want %d", path, rec.Code, want)
		}
	}
}

func TestHandleBuiltinPanics(t *testing.T) {
	s := NewInfo(DefaultConfig(), &infraoperator.Operator{}, BuildParams{})
	defer func() {
		if recover() == nil {
			t.Error("expected panic on a built-in pattern")
		}
	}()
	s.Handle("/metrics", http.NotFoundHandler())
}

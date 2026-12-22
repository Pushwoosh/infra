package infragrpcserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayIgnoresMethodOverride(t *testing.T) {
	gw := NewGateway(&GrpcGatewayConfig{}, nil)

	var deleted bool
	err := gw.Mux().HandlePath(http.MethodDelete, "/v1/items/{id}", func(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
		deleted = true
		w.WriteHeader(http.StatusOK)
	})
	if err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodPost, "/v1/items/1", strings.NewReader("a=b"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-HTTP-Method-Override", http.MethodDelete)
	w := httptest.NewRecorder()
	gw.Mux().ServeHTTP(w, r)

	if deleted {
		t.Fatal("POST with X-HTTP-Method-Override reached the DELETE handler")
	}
	if w.Code == http.StatusOK {
		t.Fatalf("unexpected status %d", w.Code)
	}
}

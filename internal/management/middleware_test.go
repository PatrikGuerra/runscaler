package management

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestLimits(t *testing.T) {
	cfg := HTTPSConfig{Concurrency: 1, RequestsPerMinute: 5, BodyBytes: 4}
	entered, release := make(chan struct{}), make(chan struct{})
	handler := limitRequests(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	send := func(body string, length int64) int {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.ContentLength = length
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, length := range []int64{5, -1} {
		if code := send("12345", length); code != 413 {
			t.Fatalf("oversize: %d", code)
		}
	}
	done := make(chan int, 1)
	go func() { done <- send("1234", 4) }()
	<-entered
	for _, want := range []int{503, 503, 429} {
		if code := send("", 0); code != want {
			t.Errorf("expected %d, got %d", want, code)
		}
	}
	close(release)
	if code := <-done; code != 204 {
		t.Fatalf("valid request: %d", code)
	}
}

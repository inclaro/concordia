package fetch_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/inclaro/concordia/internal/fetch"
)

func TestGetRefusesHTTP(t *testing.T) {
	_, err := fetch.Get(t.Context(), nil, "http://example.invalid/x")
	if err == nil || !strings.Contains(err.Error(), "only https URLs are fetched") {
		t.Fatalf("Get error = %v", err)
	}
}

func TestGetHTTPStatusErrorsDoNotExposeURL(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		status        int
	}{
		{"not found", "HTTP status 404", http.StatusNotFound},
		{"server failure", "HTTP status 500", http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer server.Close()

			_, err := fetch.Get(t.Context(), server.Client(), server.URL+"/private?token=secret")
			if err == nil {
				t.Fatal("Get succeeded for an error status")
			}

			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("Get error = %v; want %q", err, tc.message)
			}

			if strings.Contains(err.Error(), server.URL) || strings.Contains(err.Error(), "secret") {
				t.Errorf("Get error exposes the request URL: %v", err)
			}
		})
	}
}

func TestStreamBodyLimit(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "12345")
	}))
	defer server.Close()

	for _, tc := range []struct {
		name  string
		limit int64
	}{
		{"exact limit", 5},
		{"over limit", 4},
		{"maximum", math.MaxInt64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer

			err := fetch.Stream(t.Context(), server.Client(), server.URL, &body, fetch.Limits{MaxBytes: tc.limit})
			if tc.name == "over limit" {
				if err == nil || !strings.Contains(err.Error(), "larger than") {
					t.Fatalf("Stream error = %v", err)
				}

				return
			}

			if err != nil || body.String() != "12345" {
				t.Fatalf("Stream = %q, %v", body.String(), err)
			}
		})
	}
}

func TestStreamLargeAndSmallByteLimits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      string
		wantError string
		limit     int64
	}{
		{"small overflow", "12345678901", "larger than 10 bytes", 10},
		{"empty limit", "x", "larger than 0 bytes", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			var body bytes.Buffer

			err := fetch.Stream(t.Context(), server.Client(), server.URL, &body, fetch.Limits{MaxBytes: tc.limit})
			if err == nil {
				t.Fatal("overflow was accepted")
			}

			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error=%v; want %q", err, tc.wantError)
			}

			if int64(body.Len()) > tc.limit {
				t.Fatalf("wrote %d bytes past limit %d", body.Len(), tc.limit)
			}
		})
	}
}

func TestGetRefusesHTTPRedirect(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/x", http.StatusFound)
	}))
	defer server.Close()

	client := fetch.NewClient()

	client.Transport = server.Client().Transport
	defer client.CloseIdleConnections()

	_, err := fetch.Get(t.Context(), client, server.URL)
	if err == nil || !strings.Contains(err.Error(), "redirect to a URL that is not https") {
		t.Fatalf("Get error = %v", err)
	}
}

func TestGetBoundsRedirectLoop(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	defer server.Close()

	transport, ok := server.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("test server client has no HTTP transport")
	}

	// Keep the redirect hostname public so address policy does not mask the loop limit.
	// Only the injected transport resolves this fixture hostname to the TLS test server.
	transport = transport.Clone()
	transport.TLSClientConfig.ServerName = "127.0.0.1"
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, server.Listener.Addr().String())
	}
	client := fetch.NewClient()

	client.Transport = transport
	defer client.CloseIdleConnections()

	_, err := fetch.Get(t.Context(), client, "https://example.invalid/loop")
	if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") {
		t.Fatalf("Get error = %v", err)
	}
}

func TestGetPreservesContextCancellation(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("cancelled fetch reached the server")
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := fetch.Get(ctx, server.Client(), server.URL)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Get error = %v; want context.Canceled", err)
	}
}

func TestStreamHonorsTimeout(t *testing.T) {
	const delay = 200 * time.Millisecond

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(delay)

		_, _ = io.WriteString(w, "hello")
	}))
	defer server.Close()

	const timeout = 10 * time.Millisecond

	err := fetch.Stream(t.Context(), server.Client(), server.URL, io.Discard, fetch.Limits{MaxBytes: fetch.MaxBytes, Timeout: timeout})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stream error = %v; want context.DeadlineExceeded", err)
	}
}

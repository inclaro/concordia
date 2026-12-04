package fetch

import (
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
)

func TestRejectNonPublic(t *testing.T) {
	for _, tc := range []struct {
		name    string
		address string
		refused bool
	}{
		{"loopback", "127.0.0.1:443", true},
		{"private10", "10.0.0.1:443", true},
		{"private172", "172.16.0.1:443", true},
		{"private192", "192.168.1.1:443", true},
		{"metadata", "169.254.169.254:80", true},
		{"loopback6", "[::1]:443", true},
		{"linklocal6", "[fe80::1]:443", true},
		{"private6", "[fc00::1]:443", true},
		{"unspecified", "0.0.0.0:443", true},
		{"unspecified6", "[::]:443", true},
		{"mapped", "[::ffff:127.0.0.1]:443", true},
		{"carrierNAT", "100.64.0.1:443", true},
		{"multicast", "224.0.0.1:443", true},
		{"multicast6", "[ff02::1]:443", true},
		{"public", "93.184.216.34:443", false},
		{"public6", "[2606:2800:220:1::1]:443", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := rejectNonPublic("tcp", tc.address, nil)
			if tc.refused {
				if err == nil || !strings.Contains(err.Error(), "is not public") {
					t.Fatalf("expected non-public error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNewClientRefusesLoopback(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")

	var calls atomic.Int32

	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
	}))
	defer srv.Close()

	client := NewClient()
	defer client.CloseIdleConnections()

	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("client has no HTTP transport")
	}

	transport.TLSClientConfig.RootCAs = x509.NewCertPool()
	transport.TLSClientConfig.RootCAs.AddCert(srv.Certificate())

	_, err := Get(t.Context(), client, srv.URL)
	if err == nil || !strings.Contains(err.Error(), "is not public") {
		t.Fatalf("expected non-public error, got %v", err)
	}

	if calls.Load() != 0 {
		t.Fatal("loopback handler was called")
	}
}

func TestRedirectToRefusedAddressFails(t *testing.T) {
	var callsA, callsB atomic.Int32

	serverB := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		callsB.Add(1)
	}))
	defer serverB.Close()

	serverA := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsA.Add(1)
		http.Redirect(w, r, serverB.URL, http.StatusFound)
	}))
	defer serverA.Close()

	client := newClient(func(_ string, address string, _ syscall.RawConn) error {
		if address == serverA.Listener.Addr().String() {
			return nil
		}

		return fmt.Errorf("refused dial to %s", address)
	})
	defer client.CloseIdleConnections()

	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("client has no HTTP transport")
	}

	transport.Proxy = nil
	transport.TLSClientConfig.RootCAs = x509.NewCertPool()
	transport.TLSClientConfig.RootCAs.AddCert(serverA.Certificate())
	transport.TLSClientConfig.RootCAs.AddCert(serverB.Certificate())

	_, err := Get(t.Context(), client, serverA.URL)
	if err == nil || !strings.Contains(err.Error(), "is not public") {
		t.Fatalf("expected non-public redirect error, got %v", err)
	}

	if callsA.Load() != 1 || callsB.Load() != 0 {
		t.Fatalf("handler calls: A=%d B=%d", callsA.Load(), callsB.Load())
	}
}

func TestDefaultClientRefusesLiteralHostsWithProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	for _, host := range []string{"localhost", "app.localhost", "LOCALHOST.", "127.0.0.1", "[::1]", "[::ffff:127.0.0.1]"} {
		t.Run(host, func(t *testing.T) {
			_, err := Get(t.Context(), nil, "https://"+host+"/secret")
			if err == nil || !strings.Contains(err.Error(), "is not public") {
				t.Fatalf("expected non-public error, got %v", err)
			}
		})
	}
}

func TestRefuseLiteralHostAllowsPublicTargets(t *testing.T) {
	for _, host := range []string{"example.com", "93.184.216.34", "[2606:2800:220:1::1]"} {
		t.Run(host, func(t *testing.T) {
			u, err := url.Parse("https://" + host)
			if err != nil {
				t.Fatal(err)
			}

			if err := refuseLiteralHost(u); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInjectedClientCanFetchLoopback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("injected"))
	}))
	defer srv.Close()

	data, err := Get(t.Context(), srv.Client(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	if string(data) != "injected" {
		t.Fatalf("body = %q", data)
	}
}

func TestHTTPSProxyAllowsPrivateDial(t *testing.T) {
	for _, variable := range []string{"HTTPS_PROXY", "https_proxy"} {
		t.Run(variable, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", "")
			t.Setenv("https_proxy", "")
			t.Setenv(variable, "http://127.0.0.1:1")

			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("private dial"))
			}))
			defer srv.Close()

			client := NewClient()
			defer client.CloseIdleConnections()

			transport, ok := client.Transport.(*http.Transport)
			if !ok {
				t.Fatal("client has no HTTP transport")
			}

			// Exercise the proxy's private-address dial without depending on
			// net/http's process-wide cached proxy environment.
			transport.Proxy = nil
			transport.TLSClientConfig.RootCAs = x509.NewCertPool()
			transport.TLSClientConfig.RootCAs.AddCert(srv.Certificate())

			body, err := Get(t.Context(), client, srv.URL)
			if err != nil {
				t.Fatal(err)
			}

			if string(body) != "private dial" {
				t.Fatalf("body = %q", body)
			}
		})
	}
}

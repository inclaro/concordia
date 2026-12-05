// Package fetch downloads https resources. It is the only code of the tool that uses the network.
package fetch

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

// Timeout is the time limit of one fetch.
const Timeout = 30 * time.Second

// MaxBytes is the largest body that Get accepts.
const MaxBytes = 32 << 20

// maxRedirects is the limit of net/http for redirects.
const maxRedirects = 10

// NewClient gives an HTTP client that refuses non-public addresses and follows only https redirects, at most 10.
// An explicit HTTPS proxy owns DNS and destination policy; its address may be private.
func NewClient() *http.Client {
	if os.Getenv("HTTPS_PROXY") != "" || os.Getenv("https_proxy") != "" {
		return newClient(nil)
	}

	return newClient(rejectNonPublic)
}

func newClient(control func(network, address string, c syscall.RawConn) error) *http.Client {
	return &http.Client{
		Timeout: Timeout,
		Transport: &http.Transport{
			Proxy:             http.ProxyFromEnvironment,
			DialContext:       (&net.Dialer{Timeout: Timeout, Control: control}).DialContext,
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2: true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return errors.New("redirect to a URL that is not https")
			}

			if len(via) >= maxRedirects {
				return errors.New("stopped after 10 redirects")
			}

			return refuseLiteralHost(req.URL)
		},
	}
}

var carrierGradeNAT = netip.MustParsePrefix("100.64.0.0/10")

// rejectNonPublic runs after DNS resolution, before connecting to the resolved address.
func rejectNonPublic(_, address string, _ syscall.RawConn) error {
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("fetch: invalid dial address: %w", err)
	}

	addr := endpoint.Addr().Unmap()
	// IsPrivate includes fc00::/7; IsMulticast includes link- and interface-local multicast.
	switch {
	case addr.IsLoopback(), addr.IsPrivate(), addr.IsLinkLocalUnicast(),
		addr.IsMulticast(), addr.IsUnspecified(), carrierGradeNAT.Contains(addr):
		return fmt.Errorf("fetch: address %s is not public", addr)
	}

	return nil
}

func refuseLiteralHost(u *url.URL) error {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("fetch: address %s is not public", host)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		return rejectNonPublic("", netip.AddrPortFrom(addr, 0).String(), nil)
	}

	return nil
}

// Get downloads an https URL. It gives an error for other schemes, a status other than 200,
// or a body larger than MaxBytes. The error texts do not contain the URL.
// When ctx ends, the error wraps the error of ctx.
func Get(ctx context.Context, client *http.Client, uri string) ([]byte, error) {
	var body bytes.Buffer

	if err := Stream(ctx, client, uri, &body, Limits{MaxBytes: MaxBytes, Timeout: Timeout}); err != nil {
		return nil, err
	}

	return body.Bytes(), nil
}

// Limits are the size and time limits of one download.
type Limits struct {
	// MaxBytes is the largest body that is accepted.
	MaxBytes int64
	// Timeout is the time limit of the whole download.
	Timeout time.Duration
}

// Stream downloads an https URL into dst, for bodies that are too large to keep in memory. It gives the same
// errors as Get, with the limits of the call. limits.Timeout limits the whole download; zero adds no limit, so
// only ctx and the client limit the time.
func Stream(ctx context.Context, client *http.Client, uri string, dst io.Writer, limits Limits) error {
	if !strings.HasPrefix(uri, "https://") {
		return errors.New("only https URLs are fetched")
	}

	fetchCtx, cancel := ctx, context.CancelFunc(func() {})
	if limits.Timeout > 0 {
		fetchCtx, cancel = context.WithTimeout(ctx, limits.Timeout)
	}

	defer cancel()

	req, err := fetchRequest(fetchCtx, uri, client == nil)
	if err != nil {
		return err
	}

	if client == nil {
		client = NewClient()
		defer client.CloseIdleConnections()
	}

	resp, err := client.Do(req)
	if err != nil {
		return requestError(ctx, err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP status %d", resp.StatusCode)
	}

	_, err = io.Copy(dst, io.LimitReader(resp.Body, limits.MaxBytes))
	if err != nil {
		return requestError(ctx, err)
	}

	return checkBodyEnd(ctx, resp.Body, limits.MaxBytes)
}

func checkBodyEnd(ctx context.Context, body io.Reader, maxBytes int64) error {
	var extra [1]byte

	n, err := io.ReadFull(body, extra[:])
	if n > 0 {
		if maxBytes < 1<<20 {
			return fmt.Errorf("the body is larger than %d bytes", maxBytes)
		}

		return fmt.Errorf("the body is larger than %d MiB", maxBytes>>20) //nolint:mnd // MiB shift.
	}

	if err != nil && !errors.Is(err, io.EOF) {
		return requestError(ctx, err)
	}

	return nil
}

func fetchRequest(ctx context.Context, uri string, publicOnly bool) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, http.NoBody)
	if err != nil {
		return nil, errors.New("request is not valid")
	}

	if publicOnly {
		if err := refuseLiteralHost(req.URL); err != nil {
			return nil, err
		}
	}

	return req, nil
}

// requestError gives the error of a failed request without the URL. When ctx ended, it wraps the error of ctx.
func requestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("fetch: %w", ctx.Err())
	}

	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}

	return err
}

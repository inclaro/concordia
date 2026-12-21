// Package remote downloads remote CALM resources and pins them in the lockfile.
package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/fetch"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/workspace"
)

// CacheDir is the workspace-relative directory of downloaded resources.
const CacheDir = ".concordia/cache/resources"

const httpsPrefix = "https://"

// cacheDirMode is the permission of the cache directories.
const cacheDirMode = 0o750

// Resolver downloads remote resources and pins them in the lockfile.
type Resolver struct {
	lock     *workspace.Lockfile // read once, on first use
	Client   *http.Client        // fetch.NewClient() when nil
	Root     string              // absolute workspace root
	LockPath string              // absolute lockfile path
	// CacheHits counts the resources that Resolve took from the cache because the lockfile pins them.
	CacheHits int
	Offline   bool
	lockRead  bool
}

var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// CachePath gives the absolute path of the cache file for a digest ("sha256:" and 64 lower-case
// hex digits, or the hex digits alone). The bool is false when the digest is not valid: the lock
// is not trusted to name a path.
func CachePath(root, sum string) (string, bool) {
	hexSum := strings.TrimPrefix(sum, "sha256:")
	if !digestPattern.MatchString(hexSum) {
		return "", false
	}

	return filepath.Join(root, filepath.FromSlash(CacheDir), hexSum), true
}

// ValidDigest tells whether sum is "sha256:" and 64 lower-case hex digits.
func ValidDigest(sum string) bool {
	hexSum, ok := strings.CutPrefix(sum, "sha256:")

	return ok && digestPattern.MatchString(hexSum)
}

// WriteCache writes data into the cache and gives the absolute path and the hex digest.
func WriteCache(root string, data []byte) (path, hexSum string, err error) {
	sum := sha256.Sum256(data)
	hexSum = hex.EncodeToString(sum[:])
	path, _ = CachePath(root, hexSum)

	if err := os.MkdirAll(filepath.Dir(path), cacheDirMode); err != nil {
		return "", "", err
	}

	if err := fsutil.WriteFileAtomic(path, data); err != nil {
		return "", "", err
	}

	return path, hexSum, nil
}

type resourceTarget struct {
	raw string
	key string
}

// validate gives a diagnostic code and detail when the target URI is not fetched at all.
func (t *resourceTarget) validate() (code, detail string) {
	parsed, err := url.Parse(t.raw)
	if err != nil {
		// A malformed URL cannot be safely sanitized by parsing it.
		return diag.INT012, "not a valid URL"
	}

	if !strings.HasPrefix(t.raw, httpsPrefix) {
		return diag.INT012, workspace.SanitizeURI(t.raw) + ": only https URLs are fetched; add an entry to architecture.urlMapping"
	}

	if parsed.User != nil {
		return diag.INT012, workspace.SanitizeURI(t.raw) + ": userinfo in URLs is not supported"
	}

	return "", ""
}

// Resolve gives the absolute path of the local copy of uri. On failure it gives "" and a
// diagnostic code (INT012 or INT013) and a detail.
func (r *Resolver) Resolve(ctx context.Context, uri string) (path, code, detail string) {
	target := &resourceTarget{raw: uri}
	if badCode, badDetail := target.validate(); badCode != "" {
		return "", badCode, badDetail
	}

	r.readLock()

	target.key = workspace.SanitizeURI(uri)

	cached, found := r.cachedCopy(target)
	if cached != "" {
		r.CacheHits++

		return cached, "", ""
	}

	if r.Offline {
		if !found {
			return "", diag.INT012, target.key + ": not in the lockfile, and --offline is set"
		}

		return "", diag.INT012, target.key + ": not in the cache, and --offline is set"
	}

	return r.fetchAndCache(ctx, target)
}

func (r *Resolver) fetchAndCache(ctx context.Context, target *resourceTarget) (path, code, detail string) {
	data, err := fetch.Get(ctx, r.Client, target.raw)
	if err != nil {
		return "", diag.INT013, target.key + ": " + err.Error()
	}

	if !r.agreesWithLock(target, data) {
		return "", diag.INT012, "digest of " + target.key + " does not agree with the lock"
	}

	cached, _, err := WriteCache(r.Root, data)
	if err != nil {
		return "", diag.INT013, target.key + ": cannot write the cache: " + err.Error()
	}

	return cached, "", ""
}

func (r *Resolver) lockedResource(target *resourceTarget) *workspace.LockResource {
	if r.lock == nil {
		return nil
	}

	for i := range r.lock.Resources {
		entry := &r.lock.Resources[i]
		if entry.URI == target.key {
			return entry
		}
	}

	return nil
}

func (r *Resolver) agreesWithLock(target *resourceTarget, data []byte) bool {
	pin := r.lockedResource(target)

	return pin == nil || pin.SHA256 == digest.OfBytes(data)
}

// readLock reads the lockfile on the first call; a missing or bad lockfile counts as empty.
func (r *Resolver) readLock() {
	if r.lockRead {
		return
	}

	r.lockRead = true

	if lock, _, err := workspace.ReadLock(r.LockPath); err == nil {
		r.lock = lock
	}
}

// cachedCopy gives the cache file that the lockfile pins for target ("" when it
// is not there) and whether the lockfile has an entry for target.
func (r *Resolver) cachedCopy(target *resourceTarget) (path string, found bool) {
	entry := r.lockedResource(target)
	if entry == nil {
		return "", false
	}

	cached, ok := CachePath(r.Root, entry.SHA256)
	if !ok {
		return "", false
	}

	info, err := os.Lstat(cached)
	if err != nil {
		return "", true
	}

	if !info.Mode().IsRegular() {
		return "", false
	}

	sum, err := digest.OfFile(cached)
	if err != nil || sum != entry.SHA256 {
		return "", false
	}

	return cached, true
}

// ResolvePath gives the local path for an architecture.source or architecture.patterns value.
// A value without "https://" is returned unchanged with a nil ref.
func ResolvePath(ctx context.Context, r *Resolver, value string) (string, *workspace.ResourceRef, error) {
	if !strings.HasPrefix(value, httpsPrefix) {
		return value, nil, nil
	}

	p, code, detail := r.Resolve(ctx, value)
	if p == "" {
		return "", nil, diag.Fail(code, diag.Detail(detail))
	}

	return p, &workspace.ResourceRef{URI: value, AbsPath: p}, nil
}

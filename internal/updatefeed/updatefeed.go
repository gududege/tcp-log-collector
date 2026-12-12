// Package updatefeed chooses the GitHub release that Settings → About offers
// and serves its signed MyGo manifest and archive.
//
// MyGo's updater reads one manifest. This package lists the repository's
// releases, filters them by update channel, keeps the newest by publication
// time, and implements mygo.UpdateSource for that release so the updater can
// verify and install it as usual.
package updatefeed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// Channel selects which releases are offered.
type Channel string

const (
	// Stable skips prereleases and version numbers containing alpha, beta or
	// nightly.
	Stable Channel = "stable"
	// Test accepts every non-draft release, prereleases included.
	Test Channel = "test"
)

// ErrNoRelease reports that no published release has a manifest for this
// platform.
var ErrNoRelease = errors.New("no published release with an update manifest for this platform")

// Release is the newest release that matches the channel.
type Release struct {
	Tag         string
	Version     string
	Published   time.Time
	ManifestURL string
}

// Feed lists releases of one repository.
type Feed struct {
	// Client fetches the API and the assets; nil uses http.DefaultClient.
	Client *http.Client
	// Repo is "owner/name".
	Repo string
	// GOOS and GOARCH default to the running platform.
	GOOS   string
	GOARCH string
	// APIBase defaults to https://api.github.com; tests replace it.
	APIBase string
}

// NewClient returns the HTTP client used for the API, manifests and archives.
// It keeps the system's proxy settings, like MyGo's own updater.
func NewClient() *http.Client {
	transport := netproxy.Transport().Clone()
	// A startup check must not hang for minutes when the network is down.
	transport.ResponseHeaderTimeout = 30 * time.Second
	client := &http.Client{
		Transport: transport,
		// The archive is small; the check has its own shorter context.
		Timeout: 10 * time.Minute,
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if req.URL.Scheme != "https" && !(req.URL.Scheme == "http" && isLoopback(req.URL.Hostname())) {
			return errors.New("updates need HTTPS")
		}
		return nil
	}
	return client
}

// apiRelease is one entry of the GitHub releases API.
type apiRelease struct {
	TagName     string     `json:"tag_name"`
	Draft       bool       `json:"draft"`
	Prerelease  bool       `json:"prerelease"`
	PublishedAt string     `json:"published_at"`
	CreatedAt   string     `json:"created_at"`
	Assets      []apiAsset `json:"assets"`
}

type apiAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// Latest returns the newest published release that matches channel and has a
// signed update manifest for the platform. Releases are compared by
// published_at, falling back to created_at; drafts are ignored.
func (f Feed) Latest(ctx context.Context, channel Channel) (Release, error) {
	if f.Repo == "" {
		return Release{}, errors.New("update feed: repository is empty")
	}
	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}
	goos, goarch := f.GOOS, f.GOARCH
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	apiBase := f.APIBase
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	requestURL := strings.TrimRight(apiBase, "/") + "/repos/" + f.Repo + "/releases?per_page=100"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return Release{}, fmt.Errorf("list releases: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "tcp-log-collector-updater")
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("list releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return Release{}, fmt.Errorf("list releases: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	var releases []apiRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&releases); err != nil {
		return Release{}, fmt.Errorf("list releases: %w", err)
	}

	manifestName := "update-" + goos + "-" + goarch + ".json"
	var best Release
	var bestTime time.Time
	for _, r := range releases {
		if r.Draft || r.TagName == "" {
			continue
		}
		if channel != Test && (r.Prerelease || isTestVersion(r.TagName)) {
			continue
		}
		manifestURL := ""
		for _, a := range r.Assets {
			if a.Name == manifestName {
				manifestURL = a.BrowserDownloadURL
				break
			}
		}
		if manifestURL == "" {
			continue
		}
		published := parseTime(r.PublishedAt)
		if published.IsZero() {
			published = parseTime(r.CreatedAt)
		}
		if best.ManifestURL == "" || published.After(bestTime) {
			best = Release{
				Tag:         r.TagName,
				Version:     strings.TrimPrefix(strings.TrimSpace(r.TagName), "v"),
				Published:   published,
				ManifestURL: manifestURL,
			}
			bestTime = published
		}
	}
	if best.ManifestURL == "" {
		return Release{}, ErrNoRelease
	}
	return best, nil
}

// isTestVersion reports whether a release version/tag marks a test build.
func isTestVersion(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "alpha") || strings.Contains(s, "beta") || strings.Contains(s, "nightly")
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// Source serves one release's manifest and the archive it names. It
// implements mygo.UpdateSource.
type Source struct {
	client      *http.Client
	manifestURL string
}

// Source returns the MyGo update source of the release.
func (r Release) Source(client *http.Client) Source {
	if client == nil {
		client = http.DefaultClient
	}
	return Source{client: client, manifestURL: r.ManifestURL}
}

// Manifest returns the selected release's signed manifest. The prereleases
// argument is unused: the feed already selected the release for the channel.
func (s Source) Manifest(ctx context.Context, prereleases bool) (io.ReadCloser, error) {
	return s.open(ctx, s.manifestURL)
}

// Open returns the archive or delta named by the manifest.
func (s Source) Open(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	return s.open(ctx, rawURL)
}

// open fetches an update file, refusing plain HTTP outside the loopback
// interface, as MyGo's own updater does.
func (s Source) open(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return nil, fmt.Errorf("refusing to download %s: updates need HTTPS", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "tcp-log-collector-updater")
	client := s.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", rawURL, resp.Status)
	}
	return resp.Body, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

package updatefeed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLatestFiltersByChannelAndPicksNewestByTime(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/owner/repo/releases" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `[
  {"tag_name":"v3.0.0","draft":true,"published_at":"2026-07-01T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"%[1]s/3.0.0.json"}]},
  {"tag_name":"v1.8.0-rc.1","prerelease":true,"published_at":"2026-04-01T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"%[1]s/1.8.0-rc.1.json"}]},
  {"tag_name":"v2.0.0-beta.1","prerelease":false,"published_at":"2026-06-10T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"%[1]s/2.0.0-beta.1.json"}]},
  {"tag_name":"v1.5.0-beta.2","prerelease":true,"published_at":"2026-06-20T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"%[1]s/1.5.0-beta.2.json"}]},
  {"tag_name":"v1.6.0-alpha.1","prerelease":false,"published_at":"2026-06-22T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"%[1]s/1.6.0-alpha.1.json"}]},
  {"tag_name":"v1.7.0-nightly.20260101","prerelease":false,"published_at":"2026-06-23T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"%[1]s/1.7.0-nightly.json"}]},
  {"tag_name":"v1.9.0","published_at":"2026-06-25T00:00:00Z","assets":[]},
  {"tag_name":"v1.3.0","published_at":"2026-05-15T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"%[1]s/1.3.0.json"}]},
  {"tag_name":"v1.2.0","published_at":"2026-05-01T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"%[1]s/1.2.0.json"}]},
  {"tag_name":"v1.1.0","published_at":"2026-04-20T00:00:00Z",
   "assets":[{"name":"update-linux-amd64.json","browser_download_url":"%[1]s/1.1.0-linux.json"}]}
]`, base)
	}))
	defer srv.Close()
	base = srv.URL

	feed := Feed{Client: srv.Client(), Repo: "owner/repo", GOOS: "windows", GOARCH: "amd64", APIBase: srv.URL}

	stable, err := feed.Latest(context.Background(), Stable)
	if err != nil {
		t.Fatalf("stable: %v", err)
	}
	if stable.Version != "1.3.0" {
		t.Errorf("stable version = %q, want 1.3.0", stable.Version)
	}
	if want := srv.URL + "/1.3.0.json"; stable.ManifestURL != want {
		t.Errorf("stable manifest = %q, want %q", stable.ManifestURL, want)
	}

	testChannel, err := feed.Latest(context.Background(), Test)
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if testChannel.Version != "1.7.0-nightly.20260101" {
		t.Errorf("test version = %q, want 1.7.0-nightly.20260101", testChannel.Version)
	}
}

func TestLatestNoRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v1.0.0","name":"1.0.0","published_at":"2026-01-01T00:00:00Z",
			"assets":[{"name":"update-linux-amd64.json","browser_download_url":"http://example.test/linux.json"}]}]`)
	}))
	defer srv.Close()

	feed := Feed{Client: srv.Client(), Repo: "owner/repo", GOOS: "windows", GOARCH: "amd64", APIBase: srv.URL}
	_, err := feed.Latest(context.Background(), Stable)
	if !errors.Is(err, ErrNoRelease) {
		t.Fatalf("err = %v, want ErrNoRelease", err)
	}
}

func TestLatestHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()

	feed := Feed{Client: srv.Client(), Repo: "owner/repo", APIBase: srv.URL}
	_, err := feed.Latest(context.Background(), Stable)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v, want an HTTP 403 error", err)
	}
}

func TestSourceServesManifestAndArchive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update-windows-amd64.json":
			fmt.Fprint(w, `{"version":"1.2.3"}`)
		case "/archive.tar.gz":
			fmt.Fprint(w, "archive")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	release := Release{ManifestURL: srv.URL + "/update-windows-amd64.json"}
	source := release.Source(srv.Client())

	manifest, err := source.Manifest(context.Background(), false)
	if err != nil {
		t.Fatalf("Manifest: %v", err)
	}
	body, _ := io.ReadAll(manifest)
	manifest.Close()
	if string(body) != `{"version":"1.2.3"}` {
		t.Errorf("manifest body = %q", body)
	}

	archive, err := source.Open(context.Background(), srv.URL+"/archive.tar.gz")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	body, _ = io.ReadAll(archive)
	archive.Close()
	if string(body) != "archive" {
		t.Errorf("archive body = %q", body)
	}
}

func TestSourceRejectsPlainHTTP(t *testing.T) {
	source := Release{ManifestURL: "http://example.com/update.json"}.Source(nil)
	if _, err := source.Manifest(context.Background(), false); err == nil {
		t.Fatal("plain HTTP outside loopback was accepted")
	}
}

func TestLatestUsesCreatedAtWhenPublishedAtIsMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
  {"tag_name":"v1.1.0","name":"1.1.0","created_at":"2026-02-01T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"http://example.test/1.1.0.json"}]},
  {"tag_name":"v1.0.0","name":"1.0.0","created_at":"2026-01-01T00:00:00Z",
   "assets":[{"name":"update-windows-amd64.json","browser_download_url":"http://example.test/1.0.0.json"}]}
]`)
	}))
	defer srv.Close()

	feed := Feed{Client: srv.Client(), Repo: "owner/repo", GOOS: "windows", GOARCH: "amd64", APIBase: srv.URL}
	release, err := feed.Latest(context.Background(), Stable)
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if release.Version != "1.1.0" {
		t.Errorf("version = %q, want 1.1.0", release.Version)
	}
}

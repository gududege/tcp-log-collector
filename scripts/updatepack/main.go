// Command updatepack turns built binaries into the signed update archives and
// manifests that MyGo's updater reads. GoReleaser keeps producing the normal
// release artifacts; this tool writes the extra files that make MyGo's updater
// work without `mygo build`:
//
//	tcp-log-collector-update-<version>-<os>-<arch>.tar.gz
//	update-<os>-<arch>.json
//
// The archive holds the executable at its root. The manifest carries the
// version, the archive URL and size, and the Ed25519 signature of the
// archive's SHA-256 digest, as MyGo's updater expects.
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	appName       = "tcp-log-collector"
	defaultRepo   = "gududege/tcp-log-collector"
	privateKeyEnv = "MYGO_UPDATER_PRIVATE_KEY"
)

// target is one platform to pack: the os/arch names MyGo uses and the built
// binary to put in the archive.
type target struct {
	goos string
	arch string
	path string
}

// targetFlags collects repeated -target os/arch=path flags.
type targetFlags []target

func (t *targetFlags) String() string {
	parts := make([]string, 0, len(*t))
	for _, v := range *t {
		parts = append(parts, v.goos+"/"+v.arch+"="+v.path)
	}
	return strings.Join(parts, ",")
}

func (t *targetFlags) Set(v string) error {
	osArch, path, ok := strings.Cut(v, "=")
	if !ok || path == "" {
		return fmt.Errorf("want os/arch=path, got %q", v)
	}
	goos, arch, ok := strings.Cut(osArch, "/")
	if !ok || goos == "" || arch == "" {
		return fmt.Errorf("want os/arch=path, got %q", v)
	}
	*t = append(*t, target{goos: goos, arch: arch, path: path})
	return nil
}

// options are the command line settings.
type options struct {
	version   string
	tag       string
	out       string
	repo      string
	baseURL   string
	publicKey string
	targets   targetFlags
}

// manifest is MyGo's update-<target>.json. Field names and the signature
// meaning must stay compatible with github.com/egoist/mygo/internal/update.
type manifest struct {
	Version   string `json:"version"`
	Notes     string `json:"notes,omitempty"`
	Date      string `json:"date,omitempty"`
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	Signature string `json:"signature"`
}

func main() {
	var opts options
	flag.StringVar(&opts.version, "version", "", "application version, without the v prefix")
	flag.StringVar(&opts.tag, "tag", "", "release tag, such as v0.0.4")
	flag.StringVar(&opts.out, "out", "dist/updates", "directory for the archives and manifests")
	flag.StringVar(&opts.repo, "repo", defaultRepo, "GitHub repository that holds the release assets")
	flag.StringVar(&opts.baseURL, "base-url", "", "archive base URL; empty uses the GitHub release download URL")
	flag.StringVar(&opts.publicKey, "public-key", "", "optional public key to check the private key against")
	flag.Var(&opts.targets, "target", "os/arch=path of a built binary; repeat for each platform")
	flag.Parse()

	if err := run(opts); err != nil {
		fmt.Fprintln(os.Stderr, "updatepack:", err)
		os.Exit(1)
	}
}

// run writes one archive and manifest per target.
func run(opts options) error {
	if opts.version == "" {
		return errors.New("version is required")
	}
	if opts.tag == "" && opts.baseURL == "" {
		return errors.New("tag is required unless base-url is set")
	}
	if len(opts.targets) == 0 {
		return errors.New("at least one target is required")
	}

	priv, err := parsePrivateKey(os.Getenv(privateKeyEnv))
	if err != nil {
		return fmt.Errorf("%s: %w", privateKeyEnv, err)
	}
	if opts.publicKey != "" {
		pub, err := parsePublicKey(opts.publicKey)
		if err != nil {
			return fmt.Errorf("public key: %w", err)
		}
		if !pub.Equal(priv.Public()) {
			return errors.New("public key does not match the private key")
		}
	}

	base := opts.baseURL
	if base == "" {
		base = fmt.Sprintf("https://github.com/%s/releases/download/%s/", opts.repo, opts.tag)
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	if err := os.MkdirAll(opts.out, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}

	now := time.Now().UTC()
	for _, t := range opts.targets {
		archive, manifestPath, err := packTarget(opts.out, base, opts.version, t, priv, now)
		if err != nil {
			return err
		}
		fmt.Printf("%s\n%s\n", archive, manifestPath)
	}
	return nil
}

// packTarget writes the archive and manifest of one target.
func packTarget(out, base, version string, t target, priv ed25519.PrivateKey, now time.Time) (string, string, error) {
	data, err := os.ReadFile(t.path)
	if err != nil {
		return "", "", fmt.Errorf("read %s: %w", t.path, err)
	}
	if len(data) == 0 {
		return "", "", fmt.Errorf("read %s: binary is empty", t.path)
	}

	binaryName := appName
	if t.goos == "windows" {
		binaryName += ".exe"
	}
	archiveName := fmt.Sprintf("%s-update-%s-%s-%s.tar.gz", appName, version, t.goos, t.arch)
	archivePath := filepath.Join(out, archiveName)
	if err := writeArchive(archivePath, binaryName, data, now); err != nil {
		return "", "", err
	}

	digest, size, err := fileDigest(archivePath)
	if err != nil {
		return "", "", err
	}
	m := manifest{
		Version:   version,
		Date:      now.Format(time.RFC3339),
		URL:       base + archiveName,
		Size:      size,
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, digest)),
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", "", fmt.Errorf("encode manifest: %w", err)
	}
	manifestPath := filepath.Join(out, fmt.Sprintf("update-%s-%s.json", t.goos, t.arch))
	if err := writeFileAtomic(manifestPath, append(body, '\n')); err != nil {
		return "", "", err
	}
	return archivePath, manifestPath, nil
}

// writeArchive writes a tar.gz holding one executable at its root. The
// updater unpacks the entries into the app directory, so the binary's name
// must be the installed executable's name.
func writeArchive(path, name string, data []byte, now time.Time) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	gz, err := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("create %s: %w", path, err)
	}
	tw := tar.NewWriter(gz)
	header := &tar.Header{
		Name:     name,
		Typeflag: tar.TypeReg,
		Mode:     0o755,
		Size:     int64(len(data)),
		ModTime:  now,
	}
	if err := tw.WriteHeader(header); err != nil {
		return closeArchive(tw, gz, f, tmp, err)
	}
	if _, err := tw.Write(data); err != nil {
		return closeArchive(tw, gz, f, tmp, err)
	}
	if err := tw.Close(); err != nil {
		return closeArchive(tw, gz, f, tmp, err)
	}
	if err := gz.Close(); err != nil {
		return closeArchive(tw, gz, f, tmp, err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// closeArchive closes the writers after a failure and returns cause.
func closeArchive(tw *tar.Writer, gz *gzip.Writer, f *os.File, tmp string, cause error) error {
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()
	_ = os.Remove(tmp)
	return cause
}

// fileDigest returns the SHA-256 digest and size of path.
func fileDigest(path string) ([]byte, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	if err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", path, err)
	}
	return sum.Sum(nil), n, nil
}

// writeFileAtomic writes data through a temporary file renamed into place.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// parsePrivateKey decodes the base64 Ed25519 private key from the
// environment, as `mygo keygen` writes it.
func parsePrivateKey(s string) (ed25519.PrivateKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid Ed25519 private key")
	}
	return ed25519.PrivateKey(b), nil
}

// parsePublicKey decodes a base64 Ed25519 public key.
func parsePublicKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("invalid Ed25519 public key")
	}
	return ed25519.PublicKey(b), nil
}

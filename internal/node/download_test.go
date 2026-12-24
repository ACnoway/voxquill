package node

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type modelTransport func(*http.Request) (*http.Response, error)

func (f modelTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestInvalidModelEndpoint(t *testing.T) {
	for _, raw := range []string{"http://mirror.example", "https:///missing", "https://user:secret@mirror.example", "https://mirror.example?key=secret", "https://mirror.example/#part", "relative"} {
		if _, err := ModelEndpoint(raw); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("invalid endpoint accepted or exposed: %v", err)
		}
	}
}

func TestDownload(t *testing.T) {
	const rev = "1122334455667788990011223344556677889900"
	const weights = "verified"
	const config = "{}"
	spec := modelSpec{"Test", "", "", []source{{"Org/Model", "", []string{"config.json", "nested/weights"}}}}
	manifest := fmt.Sprintf(`{"sha":%q,"siblings":[
		{"rfilename":"config.json","size":2,"blobId":"%x"},
		{"rfilename":"nested/weights","size":8,"lfs":{"sha256":"%x"}},
		{"rfilename":"../escape","size":1},{"rfilename":"untrusted.py","size":1}]}`,
		rev, sha1.Sum([]byte("blob 2\x00"+config)), sha256.Sum256([]byte(weights)))
	for _, test := range []string{"success", "mirror", "truncated", "corrupt", "cancel", "conflict", "concurrent", "link", "missing metadata"} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dir := t.TempDir()
			path := filepath.Join(dir, "nested/weights")
			if test == "conflict" {
				fixture(t, path, "existing")
			}
			if test == "link" {
				if err := os.Symlink(t.TempDir(), filepath.Dir(path)); err != nil {
					t.Skip(err)
				}
			}
			host, prefix, endpoint := "huggingface.co", "", ""
			if test == "mirror" {
				host, prefix, endpoint = "mirror.example", "/hf", " https://mirror.example/hf/ "
			}
			requests := 0
			client := &http.Client{Transport: modelTransport(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Authorization") != "" || req.URL.Host != host || !strings.HasPrefix(req.URL.Path, prefix+"/") || req.URL.Scheme != "https" {
					t.Fatal("unexpected credential or destination")
				}
				body := ""
				switch strings.TrimPrefix(req.URL.RequestURI(), prefix) {
				case "/api/models/Org/Model?blobs=true":
					body = manifest
					if test == "missing metadata" {
						body = strings.ReplaceAll(body, "nested/weights", "other")
					}
				case "/Org/Model/resolve/" + rev + "/config.json":
					requests++
					body = config
				case "/Org/Model/resolve/" + rev + "/nested/weights":
					requests++
					body = weights
					switch test {
					case "truncated":
						body = "short"
					case "corrupt":
						body = "bad data"
					case "cancel":
						cancel()
					case "concurrent":
						fixture(t, path, "other writer")
					}
				default:
					t.Fatal(req.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			var last DownloadProgress
			err := download(ctx, client, spec, dir, endpoint, func(p DownloadProgress) { last = p })
			data, readErr := os.ReadFile(path)
			if (err == nil) != (test == "success" || test == "mirror") {
				t.Fatalf("unexpected result: %v", err)
			}
			switch test {
			case "success", "mirror":
				if string(data) != weights || last.Done != 10 || last.Total != 10 || requests != 2 {
					t.Fatal(string(data), last, requests)
				}
				if err := download(ctx, client, spec, dir, endpoint, nil); err != nil || requests != 2 {
					t.Fatal("existing files not reused", err, requests)
				}
			case "conflict":
				if requests != 0 || string(data) != "existing" {
					t.Fatal("modified shared directory")
				}
			case "concurrent":
				if string(data) != "other writer" {
					t.Fatal("clobbered concurrent file")
				}
			default:
				if !os.IsNotExist(readErr) || test == "cancel" && !errors.Is(err, context.Canceled) {
					t.Fatal(readErr, err)
				}
			}
			if parts, _ := filepath.Glob(filepath.Join(dir, "nested/*.part")); len(parts) != 0 {
				t.Fatal(parts)
			}
		})
	}
}

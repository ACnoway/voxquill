package node

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var revisionPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

type DownloadProgress struct {
	File        string
	Done, Total int64
}

// ModelEndpoint accepts only a local operator's HF-compatible HTTPS base URL.
// Both the manifest and the files come from this trust boundary.
func ModelEndpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "https://huggingface.co", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") {
		return "", errors.New("下载源须为 HTTPS 基地址，不含账号、密码、查询参数或片段")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// Download writes only the selected local model. No scheduler client, token,
// Python environment or task-provided URL participates in this path.
func (m ModelStatus) Download(ctx context.Context, endpoint string, progress func(DownloadProgress)) error {
	for _, spec := range catalog {
		if m.Name == spec.name && filepath.IsAbs(m.Dir) {
			client := &http.Client{Timeout: 2 * time.Hour, CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != "https" || req.URL.User != nil || len(via) >= 10 {
					return errors.New("unsafe model redirect")
				}
				return nil
			}}
			return download(ctx, client, spec, m.Dir, endpoint, progress)
		}
	}
	return errors.New("无效的模型或目录")
}

type modelFile struct {
	path, url, digest string
	size              int64
}

func fetch(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Redirect URLs can contain signed CDN credentials.
		return nil, errors.New("无法访问模型源，请检查地址、网络或代理")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("模型源 HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// Resolve main once per repository, then use only immutable revision URLs.
func (s source) manifest(ctx context.Context, client *http.Client, endpoint string) ([]modelFile, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	body, err := fetch(ctx, client, endpoint+"/api/models/"+s.repo+"?blobs=true")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var repo struct {
		SHA      string
		Siblings []struct {
			RFilename, BlobID string
			Size              int64
			LFS               *struct{ SHA256 string }
		}
	}
	if json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(&repo) != nil || !revisionPattern.MatchString(repo.SHA) {
		return nil, errors.New("模型清单无效")
	}
	var files []modelFile
	for _, name := range s.files {
		var file modelFile
		for _, item := range repo.Siblings {
			if item.RFilename != name {
				continue
			}
			digest, length := item.BlobID, sha1.Size
			if item.LFS != nil {
				digest, length = item.LFS.SHA256, sha256.Size
			}
			if b, err := hex.DecodeString(digest); err != nil || len(b) != length || item.Size <= 0 || item.Size > 8<<30 {
				return nil, fmt.Errorf("无效的文件信息：%s", name)
			}
			file = modelFile{filepath.Join(s.prefix, name), endpoint + "/" + s.repo + "/resolve/" + repo.SHA + "/" + name, digest, item.Size}
			break
		}
		if file.path == "" {
			return nil, fmt.Errorf("仓库缺少 %s", name)
		}
		files = append(files, file)
	}
	return files, nil
}

func download(ctx context.Context, client *http.Client, spec modelSpec, dir, endpoint string, progress func(DownloadProgress)) error {
	endpoint, err := ModelEndpoint(endpoint)
	if err != nil {
		return err
	}
	var pending []modelFile
	var p DownloadProgress
	for _, src := range spec.sources {
		files, err := src.manifest(ctx, client, endpoint)
		if err != nil {
			return fmt.Errorf("%s: %w", src.repo, err)
		}
		for _, f := range files {
			p.Total += f.size
		}
		pending = append(pending, files...)
	}
	var last time.Time
	report := func(n int) {
		p.Done += int64(n)
		if progress != nil && (n == 0 || time.Since(last) >= 250*time.Millisecond) {
			progress(p)
			last = time.Now()
		}
	}
	// Validate all existing files before adding anything to a shared folder.
	var missing []modelFile
	for _, f := range pending {
		path := filepath.Join(dir, f.path)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			missing = append(missing, f)
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != f.size {
			return fmt.Errorf("已有文件与仓库不一致，请另选目录：%s", path)
		}
		p.File = "校验 " + f.path
		report(0)
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		err = f.copy(ctx, io.Discard, in, report)
		in.Close()
		if err != nil {
			return fmt.Errorf("已有文件 %s：%w", path, err)
		}
	}
	for _, f := range missing {
		p.File = f.path
		report(0)
		if err := f.install(ctx, client, dir, report); err != nil {
			return fmt.Errorf("%s：%w", f.path, err)
		}
	}
	if problem := spec.check(dir); problem != "" {
		return errors.New(problem)
	}
	report(0)
	return nil
}

func (f modelFile) copy(ctx context.Context, dst io.Writer, src io.Reader, report func(int)) error {
	var h hash.Hash = sha256.New()
	if len(f.digest) == 2*sha1.Size {
		// Non-LFS files use Git's blob object ID, including the header.
		h = sha1.New()
		fmt.Fprintf(h, "blob %d\x00", f.size)
	}
	out := io.MultiWriter(dst, h)
	buf := make([]byte, 256<<10)
	limited := io.LimitReader(src, f.size+1)
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := limited.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				return err
			}
			size += int64(n)
			report(n)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if size != f.size || hex.EncodeToString(h.Sum(nil)) != f.digest {
		return errors.New("大小或内容校验失败，未覆盖文件")
	}
	return ctx.Err()
}

func (f modelFile) install(ctx context.Context, client *http.Client, dir string, report func(int)) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	// Do not write through nested links in someone else's shared model tree.
	parent := dir
	for _, part := range strings.Split(filepath.Dir(f.path), string(filepath.Separator)) {
		parent = filepath.Join(parent, part)
		if err := os.Mkdir(parent, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if info, err := os.Lstat(parent); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("不是普通目录：%s", parent)
		}
	}
	tmp, err := os.CreateTemp(parent, ".vq-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	body, err := fetch(ctx, client, f.url)
	if err == nil {
		err = f.copy(ctx, tmp, body, report)
		body.Close()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return publishFile(tmp.Name(), filepath.Join(dir, f.path))
}

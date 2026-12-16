package restbridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"cobackup/daemon/internal/model"
)

// WebDAVBackend implements StorageBackend over standard WebDAV (Alist/OpenList, Nextcloud,
// Synology, fnOS, Jianguoyun, QNAP, etc.) using pure Go net/http.
type WebDAVBackend struct {
	baseURL  string
	username string
	password string
	client   *http.Client
}

func NewWebDAVBackend(repo model.Repo, sec model.RepoSecrets) (*WebDAVBackend, error) {
	raw := strings.TrimSpace(repo.ServerURL)
	if raw == "" {
		return nil, fmt.Errorf("WebDAV 服务器地址不能为空")
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("WebDAV 地址无效: %w", err)
	}
	sub := strings.Trim(strings.TrimSpace(repo.Subpath), "/")
	basePath := strings.TrimRight(u.Path, "/")
	if sub != "" {
		u.Path = basePath + "/" + sub
	}
	u.User = nil

	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: repo.InsecureTLS},
		MaxIdleConns:    16,
		IdleConnTimeout: 60 * time.Second,
	}
	return &WebDAVBackend{
		baseURL:  strings.TrimRight(u.String(), "/"),
		username: repo.Username,
		password: sec.RestPassword,
		client:   &http.Client{Transport: tr, Timeout: 0},
	}, nil
}

func (w *WebDAVBackend) fullURL(relPath string) string {
	relPath = strings.TrimLeft(relPath, "/")
	if relPath == "" {
		return w.baseURL + "/"
	}
	return w.baseURL + "/" + relPath
}

func (w *WebDAVBackend) doReq(ctx context.Context, method, relPath string, body io.Reader, contentLen int64, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, w.fullURL(relPath), body)
	if err != nil {
		return nil, err
	}
	if contentLen >= 0 {
		req.ContentLength = contentLen
	}
	if w.username != "" || w.password != "" {
		req.SetBasicAuth(w.username, w.password)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, fmt.Errorf("%w: WebDAV HTTP %d", ErrAuth, resp.StatusCode)
	}
	return resp, nil
}

func (w *WebDAVBackend) Stat(ctx context.Context, relPath string) (int64, bool, error) {
	resp, err := w.doReq(ctx, http.MethodHead, relPath, nil, -1, nil)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, false, nil
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.ContentLength, true, nil
	}
	return 0, false, fmt.Errorf("WebDAV HEAD %s: HTTP %d", relPath, resp.StatusCode)
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}
type davResponse struct {
	Href     string        `xml:"href"`
	PropStat []davPropStat `xml:"propstat"`
}
type davPropStat struct {
	Prop   davProp `xml:"prop"`
	Status string  `xml:"status"`
}
type davProp struct {
	ContentLength int64  `xml:"getcontentlength"`
	ResourceType  string `xml:"resourcetype>collection"`
	QuotaAvail    int64  `xml:"quota-available-bytes"`
	QuotaUsed     int64  `xml:"quota-used-bytes"`
}

func (w *WebDAVBackend) List(ctx context.Context, relDir string) ([]BlobInfo, error) {
	propBody := `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:getcontentlength/><d:resourcetype/></d:prop></d:propfind>`
	target := strings.TrimRight(relDir, "/") + "/"
	if relDir == "" {
		target = ""
	}
	resp, err := w.doReq(ctx, "PROPFIND", target, strings.NewReader(propBody), int64(len(propBody)), map[string]string{
		"Depth":        "1",
		"Content-Type": "application/xml; charset=utf-8",
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusMultiStatus && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, fmt.Errorf("WebDAV PROPFIND %s: HTTP %d", relDir, resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("parse WebDAV XML: %w", err)
	}

	reqParsed, _ := url.Parse(w.fullURL(target))
	reqPathClean := strings.TrimRight(reqParsed.Path, "/")

	var out []BlobInfo
	for _, r := range ms.Responses {
		hrefDecoded, err := url.PathUnescape(r.Href)
		if err != nil {
			hrefDecoded = r.Href
		}
		if u, err := url.Parse(hrefDecoded); err == nil && u.Path != "" {
			hrefDecoded = u.Path
		}
		cleanHref := strings.TrimRight(hrefDecoded, "/")
		if cleanHref == reqPathClean {
			continue // skip self directory entry
		}
		name := path.Base(cleanHref)
		if name == "" || name == "." || name == "/" {
			continue
		}
		var sz int64
		for _, ps := range r.PropStat {
			if strings.Contains(ps.Status, "200") {
				sz = ps.Prop.ContentLength
				break
			}
		}
		out = append(out, BlobInfo{Name: name, Size: sz})
	}
	return out, nil
}

func (w *WebDAVBackend) OpenRange(ctx context.Context, relPath string, offset, length int64) (io.ReadCloser, int64, error) {
	headers := map[string]string{}
	if offset > 0 || length > 0 {
		if length > 0 {
			headers["Range"] = fmt.Sprintf("bytes=%d-%d", offset, offset+length-1)
		} else {
			headers["Range"] = fmt.Sprintf("bytes=%d-", offset)
		}
	}
	resp, err := w.doReq(ctx, http.MethodGet, relPath, nil, -1, headers)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, 0, ErrNotFound
	}
	if resp.StatusCode == http.StatusPartialContent {
		total := parseTotalFromContentRange(resp.Header.Get("Content-Range"))
		if total <= 0 {
			total = offset + resp.ContentLength
		}
		return resp.Body, total, nil
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		// Server ignored Range header; discard leading bytes if offset > 0
		if offset > 0 {
			if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
				resp.Body.Close()
				return nil, 0, err
			}
		}
		return resp.Body, resp.ContentLength, nil
	}
	resp.Body.Close()
	return nil, 0, fmt.Errorf("WebDAV GET %s: HTTP %d", relPath, resp.StatusCode)
}

func (w *WebDAVBackend) Put(ctx context.Context, relPath string, r io.Reader, size int64) error {
	// Buffer into memory if size unknown so WebDAV servers requiring Content-Length work reliably
	var body io.Reader = r
	if size < 0 {
		buf, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		body = bytes.NewReader(buf)
		size = int64(len(buf))
	}
	resp, err := w.doReq(ctx, http.MethodPut, relPath, body, size, map[string]string{
		"Content-Type": "application/octet-stream",
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("WebDAV PUT %s: HTTP %d", relPath, resp.StatusCode)
}

func (w *WebDAVBackend) Delete(ctx context.Context, relPath string) error {
	resp, err := w.doReq(ctx, http.MethodDelete, relPath, nil, -1, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("WebDAV DELETE %s: HTTP %d", relPath, resp.StatusCode)
}

func (w *WebDAVBackend) MkdirAll(ctx context.Context, relDir string) error {
	relDir = strings.Trim(relDir, "/")
	// Always ensure base repo directory exists
	_ = w.mkcol(ctx, "")
	if relDir == "" {
		return nil
	}
	cur := ""
	for _, seg := range strings.Split(relDir, "/") {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		if err := w.mkcol(ctx, cur); err != nil {
			return err
		}
	}
	return nil
}

func (w *WebDAVBackend) mkcol(ctx context.Context, relDir string) error {
	resp, err := w.doReq(ctx, "MKCOL", relDir, nil, -1, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// 201 Created, 405 Method Not Allowed (already exists), 301/302/409 (already exists on some DAV servers)
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return fmt.Errorf("WebDAV MKCOL %s: HTTP %d", relDir, resp.StatusCode)
}

// SpaceUsage queries RFC 4331 WebDAV quota-available-bytes & quota-used-bytes when supported by the server.
func (w *WebDAVBackend) SpaceUsage(ctx context.Context) (SpaceInfo, error) {
	propBody := `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:quota-available-bytes/><d:quota-used-bytes/></d:prop></d:propfind>`
	resp, err := w.doReq(ctx, "PROPFIND", "", strings.NewReader(propBody), int64(len(propBody)), map[string]string{
		"Depth":        "0",
		"Content-Type": "application/xml; charset=utf-8",
	})
	if err != nil {
		return SpaceInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return SpaceInfo{}, nil
	}
	raw, _ := io.ReadAll(resp.Body)
	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return SpaceInfo{}, nil
	}
	for _, r := range ms.Responses {
		for _, ps := range r.PropStat {
			if strings.Contains(ps.Status, "200") && (ps.Prop.QuotaAvail > 0 || ps.Prop.QuotaUsed > 0) {
				var info SpaceInfo
				if ps.Prop.QuotaAvail > 0 {
					info.FreeBytes = uint64(ps.Prop.QuotaAvail)
				}
				if ps.Prop.QuotaUsed > 0 {
					info.UsedBytes = uint64(ps.Prop.QuotaUsed)
				}
				info.TotalBytes = info.FreeBytes + info.UsedBytes
				return info, nil
			}
		}
	}
	return SpaceInfo{}, nil
}

func (w *WebDAVBackend) Close() error {
	w.client.CloseIdleConnections()
	return nil
}

func parseTotalFromContentRange(cr string) int64 {
	idx := strings.LastIndexByte(cr, '/')
	if idx < 0 {
		return -1
	}
	v, err := strconv.ParseInt(strings.TrimSpace(cr[idx+1:]), 10, 64)
	if err != nil {
		return -1
	}
	return v
}

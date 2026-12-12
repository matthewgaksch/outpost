package backups

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/models"
)

const s3DestinationPrefix = "backup_destination:"

var s3SettingsMu sync.Mutex

type S3Client struct {
	endpoint  string
	region    string
	bucket    string
	accessKey string
	secretKey string
	http      *http.Client
}

func NewS3Client(cfg models.BackupStorageConfig) (*S3Client, error) {
	ep := s3Endpoint(cfg.Endpoint)
	if ep == "" {
		return nil, fmt.Errorf("S3 endpoint is required")
	}
	bucket := strings.TrimSpace(cfg.Bucket)
	if bucket == "" {
		return nil, fmt.Errorf("S3 bucket is required")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "auto"
	}
	if err := validateS3Endpoint(ep); err != nil {
		return nil, err
	}
	return &S3Client{
		endpoint:  ep,
		region:    region,
		bucket:    bucket,
		accessKey: strings.TrimSpace(cfg.AccessKey),
		secretKey: strings.TrimSpace(cfg.SecretKey),
		http:      newS3HTTPClient(),
	}, nil
}

func s3Endpoint(endpoint string) string {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if endpoint != "" && !strings.Contains(endpoint, "://") {
		return "https://" + endpoint
	}
	return endpoint
}

func s3Destination(cfg models.BackupStorageConfig) string {
	endpoint := s3Endpoint(cfg.Endpoint)
	bucket := strings.TrimSpace(cfg.Bucket)
	if endpoint == "" || bucket == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(endpoint + "\x00" + bucket))
	return hex.EncodeToString(sum[:])
}

func newS3HTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				// Connect to the exact address that passed the policy check.
				ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
				if err != nil {
					return nil, err
				}
				if len(ips) == 0 {
					return nil, fmt.Errorf("S3 endpoint has no addresses")
				}
				for _, ip := range ips {
					if err := rejectS3Host(ctx, ip.IP.String()); err != nil {
						return nil, err
					}
				}
				for _, ip := range ips {
					var conn net.Conn
					conn, err = dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
					if err == nil {
						return conn, nil
					}
				}
				return nil, err
			},
			ResponseHeaderTimeout: 30 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			IdleConnTimeout:       90 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func s3TestsAllowPrivate(host string) bool {
	return testing.Testing() && net.ParseIP(host).IsLoopback()
}

func validateS3Endpoint(ep string) error {
	u, err := url.Parse(ep)
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("invalid S3 endpoint")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("S3 endpoint cannot contain credentials, query or fragment")
	}
	if u.Scheme != "https" && !(s3TestsAllowPrivate(u.Hostname()) && u.Scheme == "http") {
		return fmt.Errorf("S3 endpoint must use https")
	}
	return rejectS3Host(context.Background(), u.Hostname())
}

func rejectS3Host(ctx context.Context, host string) error {
	if s3TestsAllowPrivate(host) {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil {
		if files.IsBlockedIP(ip) {
			return fmt.Errorf("S3 endpoint %s is not a public address", host)
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return fmt.Errorf("S3 endpoint %s did not resolve", host)
	}
	for _, ip := range ips {
		if files.IsBlockedIP(ip.IP) {
			return fmt.Errorf("S3 endpoint %s resolves to a blocked address", host)
		}
	}
	return nil
}

func LoadS3Config(database *db.DB) models.BackupStorageConfig {
	return LoadS3ConfigWithKey(database, nil)
}

func LoadS3ConfigWithKey(database *db.DB, encKey []byte) models.BackupStorageConfig {
	if database == nil {
		return models.BackupStorageConfig{}
	}
	vals, err := database.GetSettingsByPrefix("s3_")
	if err != nil {
		return models.BackupStorageConfig{}
	}
	cfg := s3ConfigFromSettings(vals)
	cfg.SecretKey = decryptS3Secret(encKey, cfg.SecretKey)
	return cfg
}

func s3ConfigFromSettings(vals map[string]string) models.BackupStorageConfig {
	return models.BackupStorageConfig{
		Enabled:      vals["s3_enabled"] == "true",
		Endpoint:     vals["s3_endpoint"],
		Region:       vals["s3_region"],
		Bucket:       vals["s3_bucket"],
		Prefix:       vals["s3_prefix"],
		AccessKey:    vals["s3_access_key"],
		SecretKey:    vals["s3_secret_key"],
		HasSecretKey: vals["s3_secret_key"] != "",
		KeepLocal:    vals["s3_keep_local"] != "false",
	}
}

func decryptS3Secret(encKey []byte, secret string) string {
	if secret != "" && len(encKey) > 0 {
		if decoded, err := auth.DecryptSecret(encKey, secret); err == nil {
			return decoded
		}
	}
	return secret // Existing installations may still have a plaintext setting.
}

func SaveS3Config(database *db.DB, cfg models.BackupStorageConfig) error {
	return SaveS3ConfigWithKey(database, nil, cfg)
}

func SaveS3ConfigWithKey(database *db.DB, encKey []byte, cfg models.BackupStorageConfig) error {
	s3SettingsMu.Lock()
	defer s3SettingsMu.Unlock()
	oldSettings, err := database.GetSettingsByPrefix("s3_")
	if err != nil {
		return err
	}
	previous := s3ConfigFromSettings(oldSettings)
	secret := strings.TrimSpace(cfg.SecretKey)
	newEndpoint := s3Endpoint(cfg.Endpoint)
	if secret == "" {
		if newEndpoint != "" && previous.HasSecretKey && s3Endpoint(previous.Endpoint) != newEndpoint {
			return fmt.Errorf("secret_key is required when the endpoint changes")
		}
		secret = previous.SecretKey
	} else if len(encKey) > 0 {
		enc, err := auth.EncryptSecret(encKey, secret)
		if err != nil {
			return err
		}
		secret = enc
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "auto"
	}
	pairs := map[string]string{
		"s3_enabled":    strconv.FormatBool(cfg.Enabled),
		"s3_endpoint":   strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/"),
		"s3_region":     region,
		"s3_bucket":     strings.TrimSpace(cfg.Bucket),
		"s3_prefix":     strings.Trim(strings.TrimSpace(cfg.Prefix), "/"),
		"s3_access_key": strings.TrimSpace(cfg.AccessKey),
		"s3_secret_key": secret,
		"s3_keep_local": strconv.FormatBool(cfg.KeepLocal),
	}
	// Use the stored form of the secret in history, just as in active settings.
	// Saving the same destination updates its credentials for all associated backups.
	for _, destination := range []models.BackupStorageConfig{previous, s3ConfigFromSettings(pairs)} {
		id := s3Destination(destination)
		if id != "" {
			raw, err := json.Marshal(destination)
			if err != nil {
				return err
			}
			pairs[s3DestinationPrefix+id] = string(raw)
		}
	}
	return database.SaveBackupStorageSettings(pairs, s3Destination(previous))
}

func BuildRemoteKey(prefix, serverID, backupID string) string {
	p := strings.Trim(strings.TrimSpace(prefix), "/")
	name := serverID + "/" + backupID + ".tar.gz"
	if p == "" {
		return name
	}
	return p + "/" + name
}

func (c *S3Client) objectURL(key string) (*url.URL, error) {
	base, err := url.Parse(c.endpoint)
	if err != nil {
		return nil, err
	}
	cleanKey := strings.TrimLeft(key, "/")
	var segs []string
	if p := strings.Trim(base.Path, "/"); p != "" {
		segs = append(segs, strings.Split(p, "/")...)
	}
	segs = append(segs, c.bucket)
	if cleanKey != "" {
		segs = append(segs, strings.Split(cleanKey, "/")...)
	}
	var raw, esc strings.Builder
	for _, seg := range segs {
		if seg == "" {
			continue
		}
		raw.WriteByte('/')
		esc.WriteByte('/')
		raw.WriteString(seg)
		esc.WriteString(sigV4Escape(seg))
	}
	if raw.Len() == 0 {
		raw.WriteByte('/')
		esc.WriteByte('/')
	}
	base.Path = raw.String()
	base.RawPath = esc.String()
	return base, nil
}

func sigV4Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func sigV4EscapePath(p string) string {
	if p == "" {
		return "/"
	}
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = sigV4Escape(part)
	}
	return strings.Join(parts, "/")
}

func (c *S3Client) HeadBucket(ctx context.Context) error {
	u, err := c.objectURL("")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.String(), nil)
	if err != nil {
		return err
	}
	c.signRequest(req, emptySHA256)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("S3 bucket check failed (%d)", resp.StatusCode)
	}
	return nil
}

const (
	s3MultipartThreshold = 256 << 20
	s3PartSize           = 64 << 20
)

type oneShotReader struct{ r io.Reader }

func (o *oneShotReader) Read(p []byte) (int, error) { return o.r.Read(p) }

func (c *S3Client) PutObject(ctx context.Context, key string, r io.ReadSeeker, size int64, sha256Hex string) error {
	if size > s3MultipartThreshold {
		return c.putMultipart(ctx, key, r, size, sha256Hex)
	}
	u, err := c.objectURL(key)
	if err != nil {
		return err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if sha256Hex == "" {
		h := sha256.New()
		if _, err := io.Copy(h, r); err != nil {
			return err
		}
		sha256Hex = hex.EncodeToString(h.Sum(nil))
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	// A plain reader avoids sendfile and gives redirects nothing to replay.
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), &oneShotReader{r: r})
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/gzip")
	c.signRequest(req, sha256Hex)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf("S3 upload refused redirect (%d)", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("S3 upload failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (c *S3Client) GetObject(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	u, err := c.objectURL(key)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	c.signRequest(req, emptySHA256)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("S3 download refused redirect (%d)", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("S3 download failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return resp.Body, resp.ContentLength, nil
}

func (c *S3Client) DeleteObject(ctx context.Context, key string) error {
	u, err := c.objectURL(key)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u.String(), nil)
	if err != nil {
		return err
	}
	c.signRequest(req, emptySHA256)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("S3 delete failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func (c *S3Client) signRequest(req *http.Request, payloadHash string) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalHeadersMap := map[string]string{
		"host":                 req.URL.Host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	headerKeys := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	sort.Strings(headerKeys)

	var canonicalHeaders strings.Builder
	for _, k := range headerKeys {
		canonicalHeaders.WriteString(k)
		canonicalHeaders.WriteByte(':')
		canonicalHeaders.WriteString(strings.TrimSpace(canonicalHeadersMap[k]))
		canonicalHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(headerKeys, ";")

	canonicalURI := req.URL.RawPath
	if canonicalURI == "" {
		canonicalURI = sigV4EscapePath(req.URL.Path)
	}
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalQuery := req.URL.RawQuery
	canonicalReq := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	reqHashBytes := sha256.Sum256([]byte(canonicalReq))
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, c.region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(reqHashBytes[:]),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+c.secretKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(c.region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	sig := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))

	authHeader := fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.accessKey, scope, signedHeaders, sig,
	)
	req.Header.Set("Authorization", authHeader)
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

type s3Part struct {
	Number int
	ETag   string
}

func (c *S3Client) putMultipart(ctx context.Context, key string, r io.ReadSeeker, size int64, expected string) error {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	uploadID, err := c.createMultipart(ctx, key)
	if err != nil {
		return err
	}
	completed := false
	defer func() {
		if !completed {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			_ = c.abortMultipart(cleanup, key, uploadID)
		}
	}()
	h := sha256.New()
	var total int64
	var parts []s3Part
	buf := make([]byte, s3PartSize)
	for n := 1; ; n++ {
		read, rerr := io.ReadFull(r, buf)
		if rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
			return rerr
		}
		if read == 0 {
			break
		}
		total += int64(read)
		if total > size {
			return fmt.Errorf("S3 multipart source grew during upload")
		}
		h.Write(buf[:read])
		sum := sha256.Sum256(buf[:read])
		etag, perr := c.uploadPart(ctx, key, uploadID, n, buf[:read], hex.EncodeToString(sum[:]))
		if perr != nil {
			return perr
		}
		parts = append(parts, s3Part{Number: n, ETag: etag})
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
	}
	if len(parts) == 0 {
		return fmt.Errorf("empty multipart upload")
	}
	if total != size || (expected != "" && !strings.EqualFold(expected, hex.EncodeToString(h.Sum(nil)))) {
		return fmt.Errorf("S3 multipart source changed during upload")
	}
	if err := c.completeMultipart(ctx, key, uploadID, parts); err != nil {
		return err
	}
	completed = true
	return nil
}

func (c *S3Client) createMultipart(ctx context.Context, key string) (string, error) {
	u, err := c.objectURL(key)
	if err != nil {
		return "", err
	}
	u.RawQuery = "uploads="
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), nil)
	if err != nil {
		return "", err
	}
	c.signRequest(req, emptySHA256)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", fmt.Errorf("S3 multipart start failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var parsed struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", err
	}
	if parsed.UploadID == "" {
		return "", fmt.Errorf("S3 multipart start returned no upload id")
	}
	return parsed.UploadID, nil
}

func (c *S3Client) uploadPart(ctx context.Context, key, uploadID string, number int, data []byte, hash string) (string, error) {
	u, err := c.objectURL(key)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("partNumber", strconv.Itoa(number))
	q.Set("uploadId", uploadID)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.ContentLength = int64(len(data))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	c.signRequest(req, hash)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", fmt.Errorf("S3 part upload failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		return "", fmt.Errorf("S3 part response missing ETag")
	}
	return etag, nil
}

func (c *S3Client) completeMultipart(ctx context.Context, key, uploadID string, parts []s3Part) error {
	var body bytes.Buffer
	body.WriteString("<CompleteMultipartUpload>")
	for _, p := range parts {
		fmt.Fprintf(&body, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", p.Number, xmlEscape(p.ETag))
	}
	body.WriteString("</CompleteMultipartUpload>")
	sum := sha256.Sum256(body.Bytes())
	u, err := c.objectURL(key)
	if err != nil {
		return err
	}
	q := url.Values{}
	q.Set("uploadId", uploadID)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body.Bytes()))
	if err != nil {
		return err
	}
	req.ContentLength = int64(body.Len())
	payload := body.Bytes()
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(payload)), nil
	}
	req.Header.Set("Content-Type", "application/xml")
	c.signRequest(req, hex.EncodeToString(sum[:]))
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("S3 multipart complete failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	// S3 can report an embedded error after sending HTTP 200.
	var result struct {
		XMLName xml.Name `xml:"CompleteMultipartUploadResult"`
		ETag    string   `xml:"ETag"`
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(bodyBytes) > 65536 || xml.Unmarshal(bodyBytes, &result) != nil || strings.TrimSpace(result.ETag) == "" {
		return fmt.Errorf("S3 multipart completion did not confirm the object")
	}
	return nil
}

func (c *S3Client) abortMultipart(ctx context.Context, key, uploadID string) error {
	u, err := c.objectURL(key)
	if err != nil {
		return err
	}
	q := url.Values{}
	q.Set("uploadId", uploadID)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u.String(), nil)
	if err != nil {
		return err
	}
	c.signRequest(req, emptySHA256)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

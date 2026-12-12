package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const MaxPullBytes = 512 << 20 // 512 MiB

var ErrBlockedHost = errors.New("destination host resolves to a private or disallowed IP address")

var extraBlockedCIDRs = func() []*net.IPNet {
	cidrs := []string{
		"100.64.0.0/10",   // CGNAT (RFC 6598)
		"169.254.0.0/16",  // IPv4 link-local + cloud metadata
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // TEST-NET-1
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // TEST-NET-2
		"203.0.113.0/24",  // TEST-NET-3
	}
	var out []*net.IPNet
	for _, c := range cidrs {
		_, netw, _ := net.ParseCIDR(c)
		if netw != nil {
			out = append(out, netw)
		}
	}
	return out
}()

func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if !ip.IsGlobalUnicast() {
		return true
	}
	for _, c := range extraBlockedCIDRs {
		if c.Contains(ip) {
			return true
		}
	}
	return false
}

func PullFromURL(ctx context.Context, rootDir, relDir, rawURL, filename string) (string, int64, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", 0, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", 0, errors.New("only http and https URLs are supported")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return "", 0, errors.New("URL host is required")
	}

	dialer := &net.Dialer{Timeout: 15 * time.Second}
	tr := &http.Transport{
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			host, port, serr := net.SplitHostPort(addr)
			if serr != nil {
				return nil, serr
			}
			ips, rerr := net.DefaultResolver.LookupIPAddr(dctx, host)
			if rerr != nil {
				return nil, rerr
			}
			if len(ips) == 0 {
				return nil, errors.New("no IP addresses resolved")
			}
			var allowed []net.IP
			for _, ipAddr := range ips {
				if IsBlockedIP(ipAddr.IP) {
					return nil, ErrBlockedHost
				}
				allowed = append(allowed, ipAddr.IP)
			}
			var lastErr error
			for _, ip := range allowed {
				conn, derr := dialer.DialContext(dctx, network, net.JoinHostPort(ip.String(), port))
				if derr == nil {
					return conn, nil
				}
				lastErr = derr
			}
			return nil, lastErr
		},
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("blocked redirect scheme")
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "GakschOutpost/1.0 (https://outpost.gaksch.net)")

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("remote server returned HTTP %d", resp.StatusCode)
	}

	name := strings.TrimSpace(filename)
	if name == "" {
		if cd := resp.Header.Get("Content-Disposition"); cd != "" {
			if _, params, perr := mime.ParseMediaType(cd); perr == nil && params["filename"] != "" {
				name = params["filename"]
			}
		}
	}
	if name == "" {
		base := path.Base(resp.Request.URL.Path)
		if base != "" && base != "/" && base != "." {
			name = base
		}
	}
	if name == "" {
		name = "downloaded-file"
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == ".." || name == "/" || name == "" {
		return "", 0, errors.New("invalid destination filename")
	}

	destRel := filepath.ToSlash(filepath.Join(relDir, name))
	target, err := SafeJoin(rootDir, destRel)
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", 0, err
	}

	if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", 0, errors.New("refusing to replace a symlink")
	}
	out, err := os.CreateTemp(filepath.Dir(target), ".pull-*")
	if err != nil {
		return "", 0, err
	}
	tmpPath := out.Name()
	n, copyErr := io.Copy(out, io.LimitReader(resp.Body, MaxPullBytes+1))
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || n > MaxPullBytes {
		_ = os.Remove(tmpPath)
		if n > MaxPullBytes {
			return "", 0, ErrFileTooBig
		}
		if copyErr != nil {
			return "", 0, copyErr
		}
		if syncErr != nil {
			return "", 0, syncErr
		}
		return "", 0, closeErr
	}
	if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(tmpPath)
		return "", 0, errors.New("refusing to replace a symlink")
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, err
	}
	return destRel, n, nil
}

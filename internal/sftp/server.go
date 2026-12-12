package sftp

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/models"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type Server struct {
	cfg      *config.Config
	db       *db.DB
	sshCfg   *ssh.ServerConfig
	limiter  *auth.RateLimiter
	listener net.Listener
	wg       sync.WaitGroup
	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	closing  bool
}

const maxSFTPConns = 64

func NewServer(cfg *config.Config, database *db.DB) (*Server, error) {
	signer, err := loadOrCreateHostKey(cfg.SFTPKeyPath())
	if err != nil {
		return nil, err
	}

	limiter := auth.NewRateLimiter(10, 5*time.Minute)
	srv := &Server{
		cfg:     cfg,
		db:      database,
		limiter: limiter,
	}

	sshCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			return authorizeSFTPPassword(database, limiter, cfg.JWTSecret, c, string(pass))
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if !publicKeyKnown(database, c, key) {
				return nil, errors.New("authentication failed")
			}
			return &ssh.Permissions{}, nil
		},
		VerifiedPublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey, _ *ssh.Permissions, _ string) (*ssh.Permissions, error) {
			return authorizeSFTPKey(database, limiter, c, key)
		},
	}
	sshCfg.AddHostKey(signer)
	srv.sshCfg = sshCfg
	return srv, nil
}

func sftpIP(c ssh.ConnMetadata) string {
	ip := c.RemoteAddr().String()
	if host, _, err := net.SplitHostPort(ip); err == nil {
		return host
	}
	return ip
}

func authorizeSFTPPassword(database *db.DB, limiter *auth.RateLimiter, hmacSecret []byte, c ssh.ConnMetadata, pass string) (*ssh.Permissions, error) {
	ipKey := "ip:" + sftpIP(c)
	username, _, ok := ParseSFTPLogin(c.User())
	acctKey := "acct:" + strings.ToLower(username)
	if !limiter.Allow(ipKey) || (ok && !limiter.Allow(acctKey)) {
		return nil, errors.New("too many failed login attempts")
	}
	fail := func() (*ssh.Permissions, error) {
		limiter.RecordFailure(ipKey)
		if ok {
			limiter.RecordFailure(acctKey)
		}
		return nil, errors.New("authentication failed")
	}
	if !ok {
		return fail()
	}
	u, err := database.GetUserByLogin(username)
	hash := auth.DummyPasswordHash()
	password, code := pass, ""
	if err == nil && u != nil {
		hash = u.PasswordHash
		if u.TOTPEnabled {
			password, code = splitSFTPSecondFactor(pass)
		}
	}
	if err != nil || u == nil || !auth.VerifyPassword(hash, password) {
		return fail()
	}
	if u.TOTPEnabled {
		if code == "" {
			return fail()
		}
		secret, derr := auth.DecryptSecret(hmacSecret, u.TOTPSecret)
		if derr != nil {
			return fail()
		}
		if step, ok := auth.VerifyTOTP(secret, code, time.Now().UTC()); ok {
			accepted, aerr := database.AcceptTOTPStep(u.ID, step)
			if aerr != nil || !accepted {
				return fail()
			}
		} else {
			var hashes []string
			_ = json.Unmarshal([]byte(u.TOTPRecoveryJSON), &hashes)
			rem, matched := auth.ConsumeRecoveryCode(hashes, code, hmacSecret)
			if !matched {
				return fail()
			}
			b, _ := json.Marshal(rem)
			ok, uerr := database.ConsumeRecoveryJSON(u.ID, u.TOTPRecoveryJSON, string(b))
			if uerr != nil || !ok {
				return fail()
			}
		}
	}
	perms, err := finishSFTPAuth(database, u, c)
	if err != nil {
		return fail()
	}
	limiter.Reset(acctKey)
	return perms, nil
}

func splitSFTPSecondFactor(pass string) (string, string) {
	if i := strings.LastIndexAny(pass, " \t"); i > 0 {
		return pass[:i], strings.TrimSpace(pass[i+1:])
	}
	return pass, ""
}

func publicKeyKnown(database *db.DB, c ssh.ConnMetadata, key ssh.PublicKey) bool {
	username, _, ok := ParseSFTPLogin(c.User())
	if !ok {
		return false
	}
	u, err := database.GetUserByLogin(username)
	if err != nil || u == nil {
		return false
	}
	return userHasKey(database, u.ID, key)
}

func userHasKey(database *db.DB, userID string, key ssh.PublicKey) bool {
	keys, err := database.ListSSHKeys(userID)
	if err != nil {
		return false
	}
	keyBytes := key.Marshal()
	for _, k := range keys {
		parsed, _, _, _, perr := ssh.ParseAuthorizedKey([]byte(k.PublicKey))
		if perr == nil && bytes.Equal(parsed.Marshal(), keyBytes) {
			return true
		}
	}
	return false
}

func authorizeSFTPKey(database *db.DB, limiter *auth.RateLimiter, c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	ipKey := "ip:" + sftpIP(c)
	username, _, ok := ParseSFTPLogin(c.User())
	acctKey := "acct:" + strings.ToLower(username)
	if !limiter.Allow(ipKey) || (ok && !limiter.Allow(acctKey)) {
		return nil, errors.New("too many failed login attempts")
	}
	u, err := database.GetUserByLogin(username)
	if err != nil || u == nil || !userHasKey(database, u.ID, key) {
		limiter.RecordFailure(ipKey)
		if ok {
			limiter.RecordFailure(acctKey)
		}
		return nil, errors.New("authentication failed")
	}
	perms, err := finishSFTPAuth(database, u, c)
	if err != nil {
		limiter.RecordFailure(ipKey)
		limiter.RecordFailure(acctKey)
		return nil, err
	}
	limiter.Reset(acctKey)
	return perms, nil
}

func finishSFTPAuth(database *db.DB, u *models.User, c ssh.ConnMetadata) (*ssh.Permissions, error) {
	_, shortID, ok := ParseSFTPLogin(c.User())
	if !ok {
		return nil, errors.New("invalid SFTP username format (expected username.serverShortId)")
	}
	gs, err := database.GetServerByShortID(shortID)
	if err != nil {
		return nil, errors.New("server not found")
	}
	if !auth.HasPermission(database, u, gs, auth.PermSFTP) || !auth.HasPermission(database, u, gs, auth.PermFilesRead) {
		return nil, errors.New("missing SFTP permission for this server")
	}
	canWrite := "0"
	if auth.HasPermission(database, u, gs, auth.PermFilesWrite) {
		canWrite = "1"
	}
	return &ssh.Permissions{Extensions: map[string]string{"server_id": gs.ID, "can_write": canWrite}}, nil
}

// ParseSFTPLogin parses "username.shortid" (splitting on the last dot so usernames with dots work).
func ParseSFTPLogin(login string) (string, string, bool) {
	idx := strings.LastIndex(login, ".")
	if idx <= 0 || idx >= len(login)-1 {
		return "", "", false
	}
	return login[:idx], login[idx+1:], true
}

func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.cfg.SFTPListen)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closing || s.listener != nil {
		s.mu.Unlock()
		_ = ln.Close()
		return errors.New("SFTP server already started or closed")
	}
	s.listener = ln
	s.conns = make(map[net.Conn]struct{})
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			if s.closing || len(s.conns) >= maxSFTPConns {
				s.mu.Unlock()
				_ = conn.Close()
				continue
			}
			s.conns[conn] = struct{}{}
			s.wg.Add(1)
			s.mu.Unlock()
			go s.handleConn(conn)
		}
	}()
	return nil
}

func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return s.cfg.SFTPListen
}

func (s *Server) Close() error {
	s.mu.Lock()
	s.closing = true
	listener := s.listener
	conns := make([]net.Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.mu.Unlock()
	if listener != nil {
		_ = listener.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	s.wg.Wait()
	return nil
}

func (s *Server) handleConn(netConn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, netConn)
		s.mu.Unlock()
		_ = netConn.Close()
	}()
	_ = netConn.SetDeadline(time.Now().Add(15 * time.Second))
	sconn, chans, reqs, err := ssh.NewServerConn(netConn, s.sshCfg)
	_ = netConn.SetDeadline(time.Time{})
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)

	serverID := sconn.Permissions.Extensions["server_id"]
	canWrite := sconn.Permissions.Extensions["can_write"] == "1"
	serverRoot := s.cfg.ServerDataDir(serverID)

	var sessions sync.WaitGroup
	defer func() {
		_ = sconn.Close()
		sessions.Wait()
	}()
	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		sessions.Go(func() {
			started := false
			var subsystem sync.WaitGroup
			defer func() {
				_ = channel.Close()
				subsystem.Wait()
			}()
			for req := range requests {
				ok := false
				if req.Type == "subsystem" && len(req.Payload) >= 4 && string(req.Payload[4:]) == "sftp" {
					if !started {
						started = true
						ok = true
						subsystem.Go(func() { s.serveSFTP(channel, serverRoot, canWrite) })
					}
				}
				_ = req.Reply(ok, nil)
			}
		})
	}
}

func (s *Server) serveSFTP(channel ssh.Channel, rootDir string, canWrite bool) {
	defer channel.Close()
	handlers := NewChrootedHandlers(rootDir, canWrite)
	reqSrv := sftp.NewRequestServer(channel, handlers)
	if err := reqSrv.Serve(); err != nil && !errors.Is(err, io.EOF) {
		log.Printf("sftp session ended: %v", err)
	}
}

func NewChrootedHandlers(rootDir string, canWrite bool) sftp.Handlers {
	fs := &chrootFS{rootDir: rootDir, canWrite: canWrite}
	return sftp.Handlers{
		FileGet:  fs,
		FilePut:  fs,
		FileCmd:  fs,
		FileList: fs,
	}
}

type chrootFS struct {
	rootDir  string
	canWrite bool
}

func (c *chrootFS) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	p, err := files.SafeJoin(c.rootDir, r.Filepath)
	if err != nil {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	return os.Open(p)
}

func (c *chrootFS) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	if !c.canWrite {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	p, err := files.SafeJoin(c.rootDir, r.Filepath)
	if err != nil {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, err
	}
	pflags := r.Pflags()
	flags := os.O_WRONLY
	if pflags.Read {
		flags = os.O_RDWR
	}
	if pflags.Append {
		flags |= os.O_APPEND
	} else if pflags.Trunc {
		flags |= os.O_TRUNC
	}
	if pflags.Creat || pflags.Excl {
		flags |= os.O_CREATE
	}
	if pflags.Excl {
		flags |= os.O_EXCL
	}
	return os.OpenFile(p, flags, 0o644)
}

func (c *chrootFS) Filecmd(r *sftp.Request) error {
	if !c.canWrite && r.Method != "Stat" && r.Method != "Lstat" {
		return sftp.ErrSSHFxPermissionDenied
	}
	p, err := files.SafeJoin(c.rootDir, r.Filepath)
	if err != nil {
		return sftp.ErrSSHFxPermissionDenied
	}
	root, _ := files.SafeJoin(c.rootDir, "")

	switch r.Method {
	case "Setstat":
		return nil
	case "Rename":
		target, err := files.SafeJoin(c.rootDir, r.Target)
		if err != nil {
			return sftp.ErrSSHFxPermissionDenied
		}
		if p == root || target == root {
			return sftp.ErrSSHFxPermissionDenied
		}
		return os.Rename(p, target)
	case "Remove":
		if p == root {
			return sftp.ErrSSHFxPermissionDenied
		}
		return os.Remove(p)
	case "Rmdir":
		if p == root {
			return sftp.ErrSSHFxPermissionDenied
		}
		return os.Remove(p)
	case "Mkdir":
		return os.MkdirAll(p, 0o755)
	case "Symlink":
		return sftp.ErrSSHFxOpUnsupported
	default:
		return sftp.ErrSSHFxOpUnsupported
	}
}

func (c *chrootFS) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	p, err := files.SafeJoin(c.rootDir, r.Filepath)
	if err != nil {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	switch r.Method {
	case "List":
		entries, err := os.ReadDir(p)
		if err != nil {
			return nil, err
		}
		infos := make([]os.FileInfo, 0, len(entries))
		for _, e := range entries {
			if info, err := e.Info(); err == nil {
				infos = append(infos, info)
			}
		}
		return listerAt(infos), nil
	case "Stat", "Lstat":
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		return listerAt{info}, nil
	default:
		return nil, sftp.ErrSSHFxOpUnsupported
	}
}

type listerAt []os.FileInfo

func (l listerAt) ListAt(ls []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(ls, l[offset:])
	if n < len(ls) {
		return n, io.EOF
	}
	return n, nil
}

func loadOrCreateHostKey(path string) (ssh.Signer, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		return ssh.ParsePrivateKey(b)
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	pemBlock, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hostkey-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(pem.EncodeToMemory(pemBlock)); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return nil, err
	}
	return ssh.NewSignerFromKey(priv)
}

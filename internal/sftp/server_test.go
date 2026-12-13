package sftp

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/models"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestSFTPRemoveIsNotRemoveAll(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "world")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(dir, "level.dat")
	if err := os.WriteFile(nested, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := NewChrootedHandlers(root, true)
	if err := fs.FileCmd.Filecmd(&sftp.Request{Method: "Rmdir", Filepath: "/world"}); err == nil {
		t.Fatal("expected rmdir of a non-empty directory to fail")
	}
	if _, err := os.Stat(nested); err != nil {
		t.Fatalf("rmdir removed nested file: %v", err)
	}
	if err := fs.FileCmd.Filecmd(&sftp.Request{Method: "Remove", Filepath: "/world"}); err == nil {
		t.Fatal("expected remove of a directory to fail")
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fs.FileCmd.Filecmd(&sftp.Request{Method: "Remove", Filepath: "/note.txt"}); err != nil {
		t.Fatalf("remove file: %v", err)
	}
}

func TestParseSFTPLogin(t *testing.T) {
	u, sid, ok := ParseSFTPLogin("operator.a1b2c3d4")
	if !ok || u != "operator" || sid != "a1b2c3d4" {
		t.Fatalf("unexpected parse: %q %q %v", u, sid, ok)
	}
	u, sid, ok = ParseSFTPLogin("john.doe.12345678")
	if !ok || u != "john.doe" || sid != "12345678" {
		t.Fatalf("unexpected parse with dots: %q %q %v", u, sid, ok)
	}
	if _, _, ok := ParseSFTPLogin("nodot"); ok {
		t.Fatal("expected failure without dot")
	}
}

func TestChrootedHandlersReadOnlyEnforcement(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hi"), 0o644)

	ro := NewChrootedHandlers(root, false)
	if err := ro.FileCmd.Filecmd(&sftp.Request{Method: "Mkdir", Filepath: "/newdir"}); err != sftp.ErrSSHFxPermissionDenied {
		t.Fatalf("expected permission denied on read-only mkdir, got %v", err)
	}
	if _, err := ro.FilePut.Filewrite(&sftp.Request{Filepath: "/evil.txt"}); err != sftp.ErrSSHFxPermissionDenied {
		t.Fatalf("expected permission denied on read-only write, got %v", err)
	}
	if _, err := ro.FileGet.Fileread(&sftp.Request{Filepath: "/hello.txt"}); err != nil {
		t.Fatalf("expected read to succeed, got %v", err)
	}
}

func TestSFTPPublicKeyAuth(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Load([]string{"--data-dir", dir, "--sftp-listen", "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	pwHash, _ := auth.HashPassword("supersecret123")
	u := &models.User{
		ID:           "u-1",
		Username:     "alice",
		Email:        "alice@example.com",
		PasswordHash: pwHash,
		Role:         models.RoleAdmin,
		TokenVersion: 1,
	}
	if err := database.CreateUser(u); err != nil {
		t.Fatal(err)
	}
	gs := &models.Server{
		ID:       "srv-1",
		ShortID:  "abc12345",
		Name:     "Test",
		Game:     "minecraft-java",
		Variant:  "paper",
		Version:  "1.21.4",
		Port:     25565,
		Protocol: "tcp",
		MemoryMB: 2048,
		CPULimit: 2,
		OwnerID:  u.ID,
	}
	if err := database.CreateServer(gs); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(cfg.ServerDataDir(gs.ID), 0o755)
	_ = os.WriteFile(filepath.Join(cfg.ServerDataDir(gs.ID), "readme.txt"), []byte("hello sftp"), 0o644)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, _ := ssh.NewPublicKey(pub)
	signer, _ := ssh.NewSignerFromKey(priv)
	authLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))

	if err := database.CreateSSHKey(&models.SSHKey{
		ID:          "k-1",
		UserID:      u.ID,
		Name:        "laptop",
		PublicKey:   authLine,
		Fingerprint: ssh.FingerprintSHA256(sshPub),
	}); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(cfg, database)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Valid registered SSH key succeeds
	cli, err := ssh.Dial("tcp", srv.Addr(), &ssh.ClientConfig{
		User:            "alice.abc12345",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("expected SSH public key auth to succeed: %v", err)
	}
	sc, err := sftp.NewClient(cli)
	if err != nil {
		_ = cli.Close()
		t.Fatalf("sftp.NewClient: %v", err)
	}
	entries, err := sc.ReadDir("/")
	_ = sc.Close()
	_ = cli.Close()
	if err != nil || len(entries) != 1 || entries[0].Name() != "readme.txt" {
		t.Fatalf("unexpected SFTP directory entries: %+v err=%v", entries, err)
	}

	// Unregistered SSH key fails
	_, unregPriv, _ := ed25519.GenerateKey(rand.Reader)
	unregSigner, _ := ssh.NewSignerFromKey(unregPriv)
	if badCli, err := ssh.Dial("tcp", srv.Addr(), &ssh.ClientConfig{
		User:            "alice.abc12345",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(unregSigner)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}); err == nil {
		_ = badCli.Close()
		t.Fatal("expected unregistered SSH key to be rejected")
	}
}

func TestSessionStillAllowedTracksAccessChanges(t *testing.T) {
	database, err := db.OpenPath(filepath.Join(t.TempDir(), "outpost.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	owner := &models.User{ID: "owner", Username: "owner", Email: "o@example.test", PasswordHash: "x", Role: models.RoleUser, TokenVersion: 1}
	sub := &models.User{ID: "sub", Username: "sub", Email: "s@example.test", PasswordHash: "x", Role: models.RoleUser, TokenVersion: 1}
	for _, u := range []*models.User{owner, sub} {
		if err := database.CreateUser(u); err != nil {
			t.Fatal(err)
		}
	}
	srv := &models.Server{ID: "srv", ShortID: "abcd1234", Name: "W", Game: "terraria", Variant: "vanilla",
		Version: "1.4.5.8", Port: 7777, Protocol: "tcp", MemoryMB: 1024, CPULimit: 1, OwnerID: owner.ID}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	if err := database.SetServerPermissions(srv.ID, sub.ID, []string{auth.PermSFTP, auth.PermFilesRead, auth.PermFilesWrite}); err != nil {
		t.Fatal(err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	sshPub, _ := ssh.NewPublicKey(pub)
	key := &models.SSHKey{ID: "k1", UserID: sub.ID, Name: "laptop",
		PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))), Fingerprint: ssh.FingerprintSHA256(sshPub)}
	if err := database.CreateSSHKey(key); err != nil {
		t.Fatal(err)
	}
	ext := map[string]string{"server_id": srv.ID, "can_write": "1", "user_id": sub.ID, "token_version": "1", "key_fp": key.Fingerprint}
	if !SessionStillAllowed(database, ext) {
		t.Fatal("unchanged session should stay allowed")
	}

	// Losing write access ends a session that was granted write.
	if err := database.SetServerPermissions(srv.ID, sub.ID, []string{auth.PermSFTP, auth.PermFilesRead}); err != nil {
		t.Fatal(err)
	}
	if SessionStillAllowed(database, ext) {
		t.Fatal("session kept write access after it was revoked")
	}
	readOnly := map[string]string{"server_id": srv.ID, "can_write": "0", "user_id": sub.ID, "token_version": "1", "key_fp": key.Fingerprint}
	if !SessionStillAllowed(database, readOnly) {
		t.Fatal("read-only session should stay allowed")
	}

	// Deleting the login key ends key-based sessions.
	if err := database.DeleteSSHKey(sub.ID, key.ID); err != nil {
		t.Fatal(err)
	}
	if SessionStillAllowed(database, readOnly) {
		t.Fatal("session survived deletion of its SSH key")
	}

	// A password change (token version bump) ends password sessions.
	pw := map[string]string{"server_id": srv.ID, "can_write": "0", "user_id": sub.ID, "token_version": "1"}
	if !SessionStillAllowed(database, pw) {
		t.Fatal("password session should be allowed before the change")
	}
	sub.TokenVersion = 2
	if err := database.UpdateUser(sub); err != nil {
		t.Fatal(err)
	}
	if SessionStillAllowed(database, pw) {
		t.Fatal("session survived a password change")
	}
}

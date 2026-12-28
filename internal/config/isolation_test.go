package config

import "testing"

func TestLocalDockerPolicy(t *testing.T) {
	t.Setenv("OUTPOST_LOCAL_DOCKER_ONLY", "true")
	t.Setenv("OUTPOST_DATA_DIR", t.TempDir())
	t.Setenv("OUTPOST_DOCKER_HOST", "tcp://example.test:2375")
	if _, err := Load(nil); err == nil {
		t.Fatal("network endpoint accepted")
	}
	t.Setenv("OUTPOST_DOCKER_HOST", "unix:///tmp/example.sock")
	t.Setenv("OUTPOST_LISTEN", "127.0.0.1:8080")
	t.Setenv("OUTPOST_PUBLIC_LISTEN", "127.0.0.1:8080")
	if _, err := Load(nil); err == nil {
		t.Fatal("overlapping listener")
	}
	t.Setenv("OUTPOST_PUBLIC_LISTEN", "127.0.0.1:8081")
	if _, err := Load(nil); err != nil {
		t.Fatal(err)
	}
}

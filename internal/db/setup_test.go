package db

import (
	"errors"
	"github.com/matthewgaksch/outpost/internal/models"
	"testing"
)

func TestFirstUserAcrossTwoConnections(t *testing.T) {
	dir := t.TempDir()
	done := make(chan error, 2)
	for _, name := range []string{"one", "two"} {
		d, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		go func() {
			done <- d.CreateFirstUser(&models.User{ID: name, Username: name, Email: name + "@example.test", Role: models.RoleAdmin, PasswordHash: "fixture"})
		}()
	}
	a, b := <-done, <-done
	if !(a == nil && errors.Is(b, ErrAlreadySetup) || b == nil && errors.Is(a, ErrAlreadySetup)) {
		t.Fatalf("setup results %v %v", a, b)
	}
}

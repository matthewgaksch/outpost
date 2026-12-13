package games

import (
	"context"
	"slices"
	"testing"

	"github.com/matthewgaksch/outpost/internal/models"
)

func TestBedrockNetherNet(t *testing.T) {
	d := NewMinecraftBedrockDriver()
	dir := t.TempDir()
	srv := &models.Server{Port: 19133, Protocol: d.Meta().Protocol, InstalledBuild: "test"}
	prepare := func() *ContainerSpec {
		t.Helper()
		spec, err := d.Prepare(context.Background(), srv, dir, dir, nil, func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		return spec
	}
	spec := prepare()
	if spec.Protocol != "both" || spec.Port != 19133 || !slices.Contains(spec.Env, "SERVER_UDP_PORTS=19133") {
		t.Fatal(spec)
	}
	settings, err := d.ReadConfig(dir)
	if err != nil || settings["transport"] != "nethernet" || settings["server-portv6"] != "19133" || settings["server-udp-ports"] != "19133" || settings["enable-lan-visibility"] != "false" {
		t.Fatal(settings, err)
	}
	if err := d.WriteConfig(dir, map[string]string{"server-public-ip": "example.test:19133"}); err == nil {
		t.Fatal("accepted hostname with port")
	}
	if err := d.WriteConfig(dir, map[string]string{"server-public-ip": "203.0.113.7", "server-port": "19134"}); err != nil {
		t.Fatal(err)
	}
	srv.Port = 19134
	spec = prepare()
	settings, err = d.ReadConfig(dir)
	if err != nil || settings["server-public-ip"] != "203.0.113.7" || !slices.Contains(spec.Env, "SERVER_UDP_PORTS=19134") {
		t.Fatal(settings, spec, err)
	}
	if err := d.WriteConfig(dir, map[string]string{"server-udp-ports": "20000:19134"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(prepare().Env, "SERVER_UDP_PORTS=20000:19134") {
		t.Fatal("changed custom NAT mapping")
	}
}

func TestBedrockLegacyUDP(t *testing.T) {
	d := NewMinecraftBedrockDriver()
	dir := t.TempDir()
	if err := d.WriteConfig(dir, map[string]string{"transport": "raknet", "allow-list": "true"}); err != nil {
		t.Fatal(err)
	}
	spec, err := d.Prepare(context.Background(), &models.Server{Port: 19132, Protocol: "udp", InstalledBuild: "test"}, dir, dir, nil, func(string) {})
	if err != nil || spec.Protocol != "udp" {
		t.Fatal(spec, err)
	}
	cfg, err := d.ReadConfig(dir)
	if err != nil || cfg["transport"] != "raknet" || cfg["allow-list"] != "true" {
		t.Fatal(cfg, err)
	}
}

func TestBedrockPortChange(t *testing.T) {
	for before, want := range map[string]string{
		"19132":                     "19133",
		"19132:19132":               "19133",
		"203.0.113.7:19132:19132":   "203.0.113.7:19133:19133",
		"[2001:db8::1]:19132:19132": "[2001:db8::1]:19133:19133",
		"20000:19132":               "20000:19132",
		"19132-19135:19132-19135":   "19132-19135:19132-19135",
	} {
		if got := bedrockMapping(map[string]string{"server-port": "19132", "server-udp-ports": before}, "19133"); got != want {
			t.Errorf("%s -> %s, want %s", before, got, want)
		}
	}
}

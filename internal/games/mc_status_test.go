package games

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func TestMinecraftPlayerCount(t *testing.T) {
	t.Run("Java returns distinct known zero and nonzero counts", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		go func() {
			for _, payload := range []string{`{"players":{"online":0,"max":10}}`, `{"players":{"online":2,"max":10}}`, `{}`} {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				reader := bufio.NewReader(conn)
				if count, err := binary.ReadUvarint(reader); err == nil && count <= 512 {
					_, _ = io.CopyN(io.Discard, reader, int64(count)+2)
					packet := append([]byte{0, byte(len(payload))}, payload...)
					_, _ = conn.Write(append([]byte{byte(len(packet))}, packet...))
				}
				_ = conn.Close()
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		for _, want := range []int{0, 2} {
			got := QueryMinecraftPlayerCount(ctx, "minecraft-java", listener.Addr().String())
			if got == nil || got.Online != want || got.Max != 10 {
				t.Fatalf("got %+v, want %d/10", got, want)
			}
		}
		if got := QueryMinecraftPlayerCount(ctx, "minecraft-java", listener.Addr().String()); got != nil {
			t.Fatalf("missing players field gave %+v", got)
		}
	})

	t.Run("Bedrock", func(t *testing.T) {
		listener, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		go func() {
			var ping [64]byte
			n, addr, err := listener.ReadFrom(ping[:])
			if err != nil || n != 33 {
				return
			}
			response := append([]byte{0x1c}, ping[1:9]...)
			response = binary.BigEndian.AppendUint64(response, 42)
			response = append(response, rakNetMagic...)
			payload := "MCPE;Fixture;999;1.21;3;10;"
			response = binary.BigEndian.AppendUint16(response, uint16(len(payload)))
			_, _ = listener.WriteTo(append(response, payload...), addr)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if got := QueryMinecraftPlayerCount(ctx, "minecraft-bedrock", listener.LocalAddr().String()); got == nil || got.Online != 3 || got.Max != 10 {
			t.Fatalf("got %+v, want 3/10", got)
		}
	})
}

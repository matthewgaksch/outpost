package games

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

type MinecraftPlayerCount struct {
	Online int `json:"online"`
	Max    int `json:"max"`
}

func QueryMinecraftPlayerCount(ctx context.Context, game, addr string) *MinecraftPlayerCount {
	network := "tcp"
	if game == "minecraft-bedrock" {
		network = "udp"
	}
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if game == "minecraft-bedrock" {
		return queryBedrockPlayerCount(conn)
	}
	if game == "minecraft-java" || game == "velocity" {
		host, port, _ := net.SplitHostPort(addr)
		return queryJavaPlayerCount(conn, host, port)
	}
	return nil
}

func queryJavaPlayerCount(conn net.Conn, host, port string) *MinecraftPlayerCount {
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || len(host) > 255 {
		return nil
	}
	// Java's status handshake uses unsigned VarInt encoding. Protocol -1 requests
	// status regardless of the Minecraft version running on the server.
	packet := []byte{0, 0xff, 0xff, 0xff, 0xff, 0x0f}
	packet = binary.AppendUvarint(packet, uint64(len(host)))
	packet = append(packet, host...)
	packet = binary.BigEndian.AppendUint16(packet, uint16(p))
	packet = append(packet, 1)
	request := binary.AppendUvarint(nil, uint64(len(packet)))
	request = append(request, packet...)
	request = append(request, 1, 0)
	if _, err := conn.Write(request); err != nil {
		return nil
	}

	reader := bufio.NewReader(conn)
	size, err := binary.ReadUvarint(reader)
	if err != nil || size > 128*1024 || size < 2 {
		return nil
	}
	response := make([]byte, size)
	if _, err := io.ReadFull(reader, response); err != nil || response[0] != 0 {
		return nil
	}
	payloadSize, n := binary.Uvarint(response[1:])
	if n <= 0 || uint64(len(response)-1-n) != payloadSize {
		return nil
	}
	var status struct {
		Players *struct {
			Online *int `json:"online"`
			Max    *int `json:"max"`
		} `json:"players"`
	}
	if err := json.Unmarshal(response[1+n:], &status); err != nil || status.Players == nil ||
		status.Players.Online == nil || status.Players.Max == nil {
		return nil
	}
	return playerCount(*status.Players.Online, *status.Players.Max)
}

var rakNetMagic = []byte{0x00, 0xff, 0xff, 0x00, 0xfe, 0xfe, 0xfe, 0xfe, 0xfd, 0xfd, 0xfd, 0xfd, 0x12, 0x34, 0x56, 0x78}

func queryBedrockPlayerCount(conn net.Conn) *MinecraftPlayerCount {
	stamp := uint64(time.Now().UnixNano())
	ping := binary.BigEndian.AppendUint64([]byte{1}, stamp)
	ping = append(ping, rakNetMagic...)
	ping = binary.BigEndian.AppendUint64(ping, stamp)
	if _, err := conn.Write(ping); err != nil {
		return nil
	}
	var reply [2048]byte
	n, err := conn.Read(reply[:])
	if err != nil || n < 35 || reply[0] != 0x1c || binary.BigEndian.Uint64(reply[1:9]) != stamp ||
		!bytes.Equal(reply[17:33], rakNetMagic) {
		return nil
	}
	length := int(binary.BigEndian.Uint16(reply[33:35]))
	if length > n-35 {
		return nil
	}
	parts := strings.Split(string(reply[35:35+length]), ";")
	if len(parts) < 6 || parts[0] != "MCPE" {
		return nil
	}
	online, onlineErr := strconv.Atoi(parts[4])
	max, maxErr := strconv.Atoi(parts[5])
	if onlineErr != nil || maxErr != nil {
		return nil
	}
	return playerCount(online, max)
}

func playerCount(online, max int) *MinecraftPlayerCount {
	if online < 0 || max < 0 {
		return nil
	}
	return &MinecraftPlayerCount{Online: online, Max: max}
}

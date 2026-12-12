package updater

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// The private key stays outside the repositories and candidate archives.
const releasePublicKey = `
-----BEGIN PUBLIC KEY-----
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAkcryZo6M8rnTuyXWir+2
aVfhUiEjlGen/hGH4bKfa1Bq+pUKUGHJG6/9uwUFd9fsA+/Kdp4kmVlVnHpzW4Md
rSPqabO7RGSJMLtBeo37GFNNPHioj4koamsAWzZqbB6I0eAIhKRUSUBjQF4OFMLG
Dkpk1j3pC8FZ6TR8Ch9TiuLxbLpHVwxJazt+1ld47bgEWQNa1r21zFQDkI3vaS8h
jIr/Rs3AL6zQ2T90gvPsrmn+WypW8gYSXhAmtCw1IjUEYO7LHtARFh6bjjavE1r6
zYLdDRsj6zHHKM81sWSWF6iDXDWAUNelcDxCDZxLxUNH851q28d7OZzlJNz0ecKE
SMqtmPs24KgKqRMnfzot919dbvF3Zb/jjqVc3ktLd9/Sm4ZMrwnYDpeBtQM7mw8h
Ifxn5ZeFoVWpORCM1ue9w7NPpwqQgKX5J9hJCWa856HQkBIT7Ylm16T+xKgcX6D0
wkb7RNLqTD99QO/Z8yQ+oROh4+qdCfOm5EsaeB2wnd59AgMBAAE=
-----END PUBLIC KEY-----
`
const channelOrigin = "https://outpost.gaksch.net/downloads/"

func checkManifest(data, sig []byte, channel string) (string, error) {
	block, _ := pem.Decode([]byte(releasePublicKey))
	if block == nil {
		return "", errors.New("missing release key")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", err
	}
	key, ok := pub.(*rsa.PublicKey)
	if !ok {
		return "", errors.New("invalid release key")
	}
	sum := sha256.Sum256(data)
	if err = rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
		return "", errors.New("invalid release signature")
	}
	h := strings.Fields(strings.SplitN(string(data), "\n", 2)[0])
	if len(h) != 4 || h[0] != "outpost" || h[1] != channel {
		return "", errors.New("release channel mismatch")
	}
	return h[2], nil
}
func fetchChannel(ctx context.Context, channel string) (*githubRelease, int, error) {
	switch channel {
	case "stable", "preview", "development":
	default:
		return nil, 0, fmt.Errorf("invalid Outpost channel")
	}
	client := &http.Client{Timeout: releaseMetaHTTP.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	url := channelOrigin + channel + ".txt"
	data, err := downloadBytes(ctx, client, url, 4096)
	if err != nil {
		return nil, 0, err
	}
	sig, err := downloadBytes(ctx, client, url+".sig", 1024)
	if err != nil {
		return nil, 0, err
	}
	version, err := checkManifest(data, sig, channel)
	if err != nil {
		return nil, 0, err
	}
	return &githubRelease{TagName: version, HTMLURL: "https://outpost.gaksch.net/", Body: "Verified Outpost " + channel + " channel"}, 200, nil
}

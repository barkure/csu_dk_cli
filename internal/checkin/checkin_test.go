package checkin

import (
	"crypto/aes"
	"crypto/des"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"csu_dk_cli/internal/buildings"
	"csu_dk_cli/internal/cas"
	"csu_dk_cli/internal/state"
	"csu_dk_cli/internal/zhxg"
)

func TestEncryptPasswordRoundtrip(t *testing.T) {
	salt := "1234567890abcdef"
	enc, err := cas.EncryptPassword("secret-pw", salt)
	if err != nil {
		t.Fatalf("EncryptPassword failed: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatalf("base64 decode failed: %v", err)
	}
	if len(raw) < 80 || len(raw)%aes.BlockSize != 0 {
		t.Fatalf("unexpected ciphertext len: %d", len(raw))
	}
}

func TestDESEncryptKeepsUTF8Chinese(t *testing.T) {
	key := "ABCDEFGH12345678"
	payload := map[string]any{"dkdz": "升华学生公寓13舍", "jd": 112.93}
	hexCT, err := zhxg.DESEncrypt(payload, key)
	if err != nil {
		t.Fatalf("DESEncrypt failed: %v", err)
	}
	ct, err := hex.DecodeString(hexCT)
	if err != nil {
		t.Fatalf("hex decode failed: %v", err)
	}
	block, err := des.NewCipher([]byte(key)[:8])
	if err != nil {
		t.Fatalf("des.NewCipher failed: %v", err)
	}
	plain := make([]byte, len(ct))
	for i := 0; i < len(ct); i += des.BlockSize {
		block.Decrypt(plain[i:i+des.BlockSize], ct[i:i+des.BlockSize])
	}
	pad := int(plain[len(plain)-1])
	plain = plain[:len(plain)-pad]

	var decoded map[string]any
	if err := json.Unmarshal(plain, &decoded); err != nil {
		t.Fatalf("json unmarshal failed: %v", err)
	}
	if decoded["dkdz"] != "升华学生公寓13舍" {
		t.Fatalf("unexpected dkdz: %v", decoded["dkdz"])
	}
}

type fakeChecker struct {
	target buildings.Point
}

func (f fakeChecker) CheckLocation(jd, wd float64, dklb string) (map[string]any, error) {
	d := buildings.Distance(buildings.Point{Lon: jd, Lat: wd}, f.target)
	return map[string]any{
		"code": "200",
		"data": map[string]any{
			"canDk": d <= 300,
			"pcMi":  d,
			"fwMi":  300.0,
			"yxMc":  "13舍",
		},
	}, nil
}

func TestBuildingsTrilaterationLocatesTarget(t *testing.T) {
	target := buildings.Point{Lon: 112.927611, Lat: 28.174210}
	coord, name, err := buildings.Locate(fakeChecker{target: target}, buildings.Base(), "PA")
	if err != nil {
		t.Fatalf("Locate failed: %v", err)
	}
	if name != "13舍" {
		t.Fatalf("unexpected name: %s", name)
	}
	if d := buildings.Distance(coord, target); d >= 20.0 {
		t.Fatalf("distance too large: %.2fm", d)
	}
}

func TestStateStoreRoundtripAndClear(t *testing.T) {
	store := &state.Store{Path: filepath.Join(t.TempDir(), "state.json")}
	if got := store.LastUsername(); got != "" {
		t.Fatalf("expected empty last username, got %q", got)
	}
	if err := store.Save("8209210001", state.AccountState{Token: "tok-1", DKDZ: "13舍"}); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if got := store.LastUsername(); got != "8209210001" {
		t.Fatalf("unexpected last username: %q", got)
	}
	loaded := store.Load("8209210001")
	if loaded.Token != "tok-1" || loaded.DKDZ != "13舍" {
		t.Fatalf("unexpected loaded state: %+v", loaded)
	}
	if !store.Clear("8209210001") {
		t.Fatalf("expected Clear to return true")
	}
	if got := store.LastUsername(); got != "" {
		t.Fatalf("expected empty last username after clear, got %q", got)
	}
}

type staticTransport struct {
	status int
	body   string
}

func (s staticTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: s.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Request:    req,
	}, nil
}

func TestPostMapsBareHTTPErrorToAuthCode(t *testing.T) {
	client, err := zhxg.NewClient("ABCDEFGH12345678", "stale-token", nil)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	client.HTTP.Transport = staticTransport{
		status: http.StatusBadRequest,
		body:   `{"timestamp":"2026-12-06T22:44:52.020+08:00","status":400,"error":"Bad Request","path":"/qxj/qxj-padkglxx/queryKqDkbc"}`,
	}
	resp, err := client.DKStatus("PA")
	if err != nil {
		t.Fatalf("DKStatus failed: %v", err)
	}
	code := fmt.Sprint(resp["code"])
	if code != "400" {
		t.Fatalf("expected code 400, got %q", code)
	}
	if !isAuthCode(code) {
		t.Fatalf("expected %q to trigger re-login", code)
	}
}

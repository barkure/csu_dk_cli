package zhxg

import (
	"bytes"
	"crypto/cipher"
	"crypto/des"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"

	"csu_dk_cli/internal/cas"
)

const (
	Origin      = "https://zhxg.csu.edu.cn"
	CASCallback = Origin + "/fdcwonsun/caslogin_h5.jsp"
	APISys      = Origin + "/znzhxgpt/basesys"
	APIQxj      = Origin + "/znzhxgpt/qxj"
	AppCode     = "znzhxgpt"

	casualChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
)

var (
	reUID = regexp.MustCompile(`var\s+uid\s*=\s*['"]([^'"]*)['"]`)
	reLZC = regexp.MustCompile(`var\s+lzc\s*=\s*['"]([^'"]*)['"]`)
)

type SavedCookie struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	Domain  string `json:"domain"`
	Path    string `json:"path"`
	Secure  bool   `json:"secure"`
	Expires *int64 `json:"expires,omitempty"`
}

func GenerateCasual(length int) string {
	out := make([]byte, length)
	max := big.NewInt(int64(len(casualChars)))
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			out[i] = casualChars[0]
			continue
		}
		out[i] = casualChars[n.Int64()]
	}
	return string(out)
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	pad := blockSize - (len(data) % blockSize)
	return append(data, bytes.Repeat([]byte{byte(pad)}, pad)...)
}

type ecbEncrypter struct {
	b         cipher.Block
	blockSize int
}

func (x *ecbEncrypter) BlockSize() int { return x.blockSize }

func (x *ecbEncrypter) CryptBlocks(dst, src []byte) {
	for len(src) > 0 {
		x.b.Encrypt(dst[:x.blockSize], src[:x.blockSize])
		src = src[x.blockSize:]
		dst = dst[x.blockSize:]
	}
}

func DESEncrypt(payload any, key string) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return "", err
	}
	body := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	block, err := des.NewCipher([]byte(key)[:8])
	if err != nil {
		return "", err
	}
	padded := pkcs7Pad(body, des.BlockSize)
	out := make([]byte, len(padded))
	(&ecbEncrypter{b: block, blockSize: des.BlockSize}).CryptBlocks(out, padded)
	return hex.EncodeToString(out), nil
}

type Client struct {
	HTTP   *http.Client
	Casual string
	Token  string
}

func NewClient(casual, token string, cookies []SavedCookie) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	if len(cookies) > 0 {
		loadCookies(jar, cookies)
	}
	if casual == "" {
		casual = GenerateCasual(16)
	}
	return &Client{
		HTTP:   &http.Client{Jar: jar, Timeout: 20 * time.Second},
		Casual: casual,
		Token:  token,
	}, nil
}

func loadCookies(jar *cookiejar.Jar, items []SavedCookie) {
	byURL := map[string][]*http.Cookie{}
	for _, item := range items {
		if item.Name == "" || item.Domain == "" {
			continue
		}
		host := strings.TrimPrefix(item.Domain, ".")
		scheme := "http"
		if item.Secure {
			scheme = "https"
		}
		path := item.Path
		if path == "" {
			path = "/"
		}
		c := &http.Cookie{
			Name:   item.Name,
			Value:  item.Value,
			Domain: item.Domain,
			Path:   path,
			Secure: item.Secure,
		}
		if item.Expires != nil {
			c.Expires = time.Unix(*item.Expires, 0)
		}
		key := scheme + "://" + host + path
		byURL[key] = append(byURL[key], c)
	}
	for rawURL, list := range byURL {
		if u, err := url.Parse(rawURL); err == nil {
			jar.SetCookies(u, list)
		}
	}
}

func (c *Client) ExportCookies() []SavedCookie {
	var out []SavedCookie
	seen := map[string]bool{}
	for _, rawURL := range []string{"https://ca.csu.edu.cn/authserver", Origin + "/"} {
		u, err := url.Parse(rawURL)
		if err != nil {
			continue
		}
		for _, ck := range c.HTTP.Jar.Cookies(u) {
			key := rawURL + "|" + ck.Name
			if seen[key] {
				continue
			}
			seen[key] = true
			domain := ck.Domain
			if domain == "" {
				domain = u.Hostname()
			}
			sc := SavedCookie{
				Name:   ck.Name,
				Value:  ck.Value,
				Domain: domain,
				Path:   ck.Path,
				Secure: ck.Secure,
			}
			if !ck.Expires.IsZero() {
				ts := ck.Expires.Unix()
				sc.Expires = &ts
			}
			out = append(out, sc)
		}
	}
	return out
}

func (c *Client) HasLoginCookie() bool {
	u, err := url.Parse("https://ca.csu.edu.cn/authserver")
	if err != nil {
		return false
	}
	for _, ck := range c.HTTP.Jar.Cookies(u) {
		if strings.EqualFold(ck.Name, "CASTGC") {
			return true
		}
	}
	return false
}

func (c *Client) Login(username, password string) (string, error) {
	pageHTML, err := cas.Login(c.HTTP, username, password, CASCallback)
	if err != nil {
		return "", err
	}
	return c.exchangeCallback(pageHTML)
}

func (c *Client) exchangeCallback(pageHTML string) (string, error) {
	uidMatch := reUID.FindStringSubmatch(pageHTML)
	if len(uidMatch) < 2 {
		return "", fmt.Errorf("CAS 回调页未返回 uid")
	}
	lzc := ""
	if m := reLZC.FindStringSubmatch(pageHTML); len(m) >= 2 {
		lzc = m[1]
	}

	payload := map[string]string{
		"tyrzpt":   "1",
		"channeld": "1",
		"yhzh":     url.QueryEscape(url.QueryEscape(uidMatch[1])),
		"lzc":      url.QueryEscape(url.QueryEscape(lzc)),
		"caasual":  c.Casual,
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, APISys+"/rbac-yh/login-other", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", cas.UA)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("deviceType", "4")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var parsed struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &parsed)
	if parsed.Data.Token == "" {
		snippet := string(body)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return "", fmt.Errorf("换取业务 token 失败：%s", snippet)
	}
	c.Token = parsed.Data.Token
	return c.Token, nil
}

func (c *Client) Post(path string, payload any) (map[string]any, error) {
	encrypted, err := DESEncrypt(payload, c.Casual)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, APIQxj+path, strings.NewReader(encrypted))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", cas.UA)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("deviceType", "4")
	req.Header.Set("Authorization", c.Token)
	req.Header.Set("token", c.Token)
	req.Header.Set("AppCode", AppCode)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		snippet := string(body)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return map[string]any{
			"code":    fmt.Sprintf("HTTP %d", resp.StatusCode),
			"message": snippet,
			"data":    nil,
		}, nil
	}
	return out, nil
}

// Truthy 解析接口里的标志位：服务端对 sfydk 等字段返回 0/1 整数，
// 有的字段返回布尔值，也兼容 "1"/"true" 字符串。
func Truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		s := strings.TrimSpace(strings.ToLower(x))
		return s == "1" || s == "true"
	default:
		return false
	}
}

func (c *Client) DKStatus(dklb string) (map[string]any, error) {
	return c.Post("/qxj-padkglxx/queryKqDkbc", map[string]any{
		"paramsData": map[string]any{"dklb": dklb},
	})
}

func (c *Client) CheckLocation(jd, wd float64, dklb string) (map[string]any, error) {
	return c.Post("/qxj-padkglxx/jcqqwzsjsfndk", map[string]any{
		"paramsData": map[string]any{"jd": jd, "wd": wd, "dklb": dklb},
	})
}

func (c *Client) SubmitDK(jd, wd float64, dkbc, dkdz string) (map[string]any, error) {
	return c.Post("/qxj-padkglxx/xspadk", map[string]any{
		"jd":     jd,
		"wd":     wd,
		"dkbc":   dkbc,
		"dkdz":   dkdz,
		"smsy":   "",
		"smfj":   "",
		"sfwcdk": 0,
	})
}

func (c *Client) MonthStats(rq, dklb string) (map[string]any, error) {
	return c.Post("/qxj-padkglxx/queryPadkKqAyListByXh", map[string]any{
		"paramsData": map[string]any{"rq": rq, "dklb": dklb},
	})
}

package cas

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	CASBase = "https://ca.csu.edu.cn/authserver"
	UA      = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36"

	aesChars = "ABCDEFGHJKMNPQRSTWXYZabcdefhijkmnprstwxyz2345678"
)

var (
	ErrPasswordRequired = errors.New("登录态已失效，请提供密码重新登录")

	reIPFrozen   = regexp.MustCompile(`您的IP[（(]([^）)]+)[）)]`)
	reScript     = regexp.MustCompile(`(?is)<script[\s\S]*?</script>`)
	reTags       = regexp.MustCompile(`<[^>]*>`)
	reWhitespace = regexp.MustCompile(`\s+`)
)

func randomFrom(chars string, length int) (string, error) {
	out := make([]byte, length)
	max := big.NewInt(int64(len(chars)))
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = chars[n.Int64()]
	}
	return string(out), nil
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	pad := blockSize - (len(data) % blockSize)
	return append(data, bytes.Repeat([]byte{byte(pad)}, pad)...)
}

func EncryptPassword(password, salt string) (string, error) {
	key := []byte(salt)
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return "", fmt.Errorf("pwdEncryptSalt 长度异常：%d", len(key))
	}
	prefix, err := randomFrom(aesChars, 64)
	if err != nil {
		return "", err
	}
	ivStr, err := randomFrom(aesChars, 16)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	plain := pkcs7Pad([]byte(prefix+password), aes.BlockSize)
	ciphertext := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, []byte(ivStr)).CryptBlocks(ciphertext, plain)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func InputValue(pageHTML, fieldID string) string {
	re := regexp.MustCompile(`(?is)<input[^>]*\bid=["']` + regexp.QuoteMeta(fieldID) + `["'][^>]*>`)
	tag := re.FindString(pageHTML)
	if tag == "" {
		return ""
	}
	reVal := regexp.MustCompile(`(?is)\bvalue=["']([^"']*)["']`)
	m := reVal.FindStringSubmatch(tag)
	if len(m) < 2 {
		return ""
	}
	return html.UnescapeString(m[1])
}

func ErrorTip(pageHTML string) string {
	re := regexp.MustCompile(`(?is)<[^>]*\bid=["']showErrorTip["'][^>]*>(.*?)</[^>]+>`)
	m := re.FindStringSubmatch(pageHTML)
	if len(m) < 2 {
		return ""
	}
	cleaned := reTags.ReplaceAllString(m[1], " ")
	cleaned = html.UnescapeString(cleaned)
	return strings.TrimSpace(reWhitespace.ReplaceAllString(cleaned, " "))
}

func DetectIPFrozen(pageHTML string) error {
	if !strings.Contains(pageHTML, "IP冻结") && !strings.Contains(pageHTML, "已被冻结") {
		return nil
	}
	suffix := ""
	if m := reIPFrozen.FindStringSubmatch(pageHTML); len(m) >= 2 {
		suffix = "（" + m[1] + "）"
	}
	return fmt.Errorf("学校统一身份认证已冻结本机 IP%s，请稍后再试", suffix)
}

func isCASHost(rawURL string) bool {
	return strings.HasPrefix(rawURL, CASBase) || strings.HasPrefix(rawURL, "https://ca.csu.edu.cn/")
}

func needsCaptcha(client *http.Client, username string) bool {
	u := fmt.Sprintf("%s/checkNeedCaptcha.htl?username=%s&_=%d",
		CASBase, url.QueryEscape(username), time.Now().UnixMilli())
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", UA)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}
	var body struct {
		IsNeed bool `json:"isNeed"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return false
	}
	return body.IsNeed
}

func Login(client *http.Client, username, password, service string) (string, error) {
	loginURL := fmt.Sprintf("%s/login?service=%s", CASBase, url.QueryEscape(service))
	req, err := http.NewRequest(http.MethodGet, loginURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UA)

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	firstBytes, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return "", err
	}
	firstHTML := string(firstBytes)

	if err := DetectIPFrozen(firstHTML); err != nil {
		return "", err
	}
	if !isCASHost(resp.Request.URL.String()) {
		return firstHTML, nil
	}

	execution := InputValue(firstHTML, "execution")
	salt := InputValue(firstHTML, "pwdEncryptSalt")
	if execution == "" || salt == "" {
		return "", errors.New("未找到 CAS 登录表单（页面结构可能已变更）")
	}

	if password == "" {
		return "", ErrPasswordRequired
	}
	if needsCaptcha(client, username) {
		return "", errors.New("CAS 要求输入验证码，请先在浏览器登录一次后再试")
	}

	encrypted, err := EncryptPassword(password, salt)
	if err != nil {
		return "", err
	}

	form := url.Values{
		"username":   {username},
		"password":   {encrypted},
		"captcha":    {""},
		"execution":  {execution},
		"_eventId":   {"submit"},
		"cllt":       {"userNameLogin"},
		"dllt":       {"generalLogin"},
		"lt":         {""},
		"rememberMe": {"true"},
	}

	postReq, err := http.NewRequest(http.MethodPost, loginURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	postReq.Header.Set("User-Agent", UA)
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	postResp, err := client.Do(postReq)
	if err != nil {
		return "", err
	}
	postBytes, err := io.ReadAll(postResp.Body)
	postResp.Body.Close()
	if err != nil {
		return "", err
	}
	postHTML := string(postBytes)

	if err := DetectIPFrozen(postHTML); err != nil {
		return "", err
	}

	if tip := ErrorTip(postHTML); tip != "" {
		switch {
		case strings.Contains(tip, "验证码"):
			return "", errors.New("CAS 要求输入验证码，请先在浏览器登录一次后再试")
		case strings.Contains(tip, "密码错误") || strings.Contains(tip, "密码有误") || strings.Contains(tip, "用户名或密码错"):
			return "", errors.New("学号或密码有误，请检查后重试")
		case strings.Contains(tip, "未激活"):
			return "", errors.New("账号未激活，请先在学校统一身份认证平台激活")
		case strings.Contains(tip, "锁定"):
			return "", errors.New("账号已被锁定，请联系学校处理")
		default:
			return "", fmt.Errorf("CAS 登录失败：%s", tip)
		}
	}

	if isCASHost(postResp.Request.URL.String()) {
		noScript := reScript.ReplaceAllString(postHTML, " ")
		snippet := strings.TrimSpace(reWhitespace.ReplaceAllString(reTags.ReplaceAllString(noScript, " "), " "))
		if len(snippet) > 160 {
			snippet = snippet[:160]
		}
		return "", fmt.Errorf("CAS 登录未完成（仍停留在登录页）：%s", snippet)
	}

	return postHTML, nil
}

package checkin

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"csu_dk_cli/internal/buildings"
	"csu_dk_cli/internal/cas"
	"csu_dk_cli/internal/state"
	"csu_dk_cli/internal/zhxg"
)

const (
	okCode           = "200"
	noTaskCode       = "331"
	jitterMeters     = 30.0
	jitterAttempts   = 2
	otherDefaultDKDZ = "长沙市"
)

var verifyDelays = []time.Duration{0, 2 * time.Second, 5 * time.Second}

type Outcome struct {
	Status  string
	Message string
	DKSJ    string
	Window  string
	DKDZ    string
}

func (o Outcome) ExitCode() int {
	switch o.Status {
	case "success", "skipped", "no_task":
		return 0
	case "waiting":
		return 2
	default:
		return 1
	}
}

func dklbForType(lx string) string {
	if lx == "2" {
		return "LX"
	}
	return "PA"
}

func outsideWindow(data map[string]any) bool {
	if canDk, _ := data["kdk"].(bool); canDk {
		return false
	}
	reason := fmt.Sprint(data["bkyy"])
	return strings.Contains(reason, "未到") ||
		strings.Contains(reason, "不在打卡时间") ||
		strings.Contains(reason, "不在时间段")
}

func persistClient(st *state.AccountState, client *zhxg.Client) {
	st.Token = client.Token
	st.Casual = client.Casual
	st.Cookies = client.ExportCookies()
}

func loginWithFallback(client *zhxg.Client, username, password string, passwordProvider func() string) error {
	if client.HasLoginCookie() {
		if _, err := client.Login(username, ""); err == nil {
			return nil
		} else if !errors.Is(err, cas.ErrPasswordRequired) {
			return err
		}
	}
	actual := password
	if actual == "" && passwordProvider != nil {
		actual = passwordProvider()
	}
	_, err := client.Login(username, actual)
	return err
}

// isAuthCode 判断是否应重新登录后重试。400 出现在缓存的 token/casual
// 失效时：服务端无法解密请求体，返回不带业务 code 的 Bad Request。
func isAuthCode(code string) bool {
	return code == "400" || code == "401" || code == "403"
}

func queryStatus(client *zhxg.Client, dklb string, st *state.AccountState) (map[string]any, string, error) {
	resp, err := client.DKStatus(dklb)
	if err != nil {
		return nil, dklb, err
	}
	code := fmt.Sprint(resp["code"])
	if isAuthCode(code) {
		return resp, dklb, nil
	}
	data, _ := resp["data"].(map[string]any)
	lx := ""
	if data != nil && data["lx"] != nil {
		lx = fmt.Sprint(data["lx"])
	}
	if lx != "" {
		st.LX = lx
	}
	expected := dklb
	if lx != "" {
		expected = dklbForType(lx)
	}
	if expected != dklb {
		nextResp, err := client.DKStatus(expected)
		return nextResp, expected, err
	}
	if code != okCode && code != noTaskCode {
		alt := "LX"
		if dklb == "LX" {
			alt = "PA"
		}
		if fb, err := client.DKStatus(alt); err == nil {
			fbCode := fmt.Sprint(fb["code"])
			if fbCode == okCode || fbCode == noTaskCode || isAuthCode(fbCode) {
				return fb, alt, nil
			}
		}
	}
	return resp, dklb, nil
}

func jitterCoord(client *zhxg.Client, p buildings.Point, dklb string, radius float64) buildings.Point {
	if radius <= 0 {
		return p
	}
	for range jitterAttempts {
		cand := buildings.Scatter(p, radius)
		judged, err := buildings.Verdict(client, cand, dklb)
		if err != nil {
			continue
		}
		if canDk, _ := judged["canDk"].(bool); canDk {
			return cand
		}
	}
	return p
}

func recentDZ(client *zhxg.Client) string {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Now().In(loc)
	today := now.Format("2006-01-02")
	monthStart := now.Format("2006-01") + "-01"

	resp, err := client.MonthStats(today, "PA")
	if err != nil || fmt.Sprint(resp["code"]) != okCode {
		return ""
	}
	data, _ := resp["data"].(map[string]any)
	rows, _ := data["bykq"].([]any)
	bestRQ, bestDZ := "", ""
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		dz, _ := row["dz"].(string)
		rq, _ := row["rq"].(string)
		if dz != "" && rq >= monthStart && rq <= today && rq > bestRQ {
			bestRQ, bestDZ = rq, dz
		}
	}
	return bestDZ
}

func confirmSubmit(client *zhxg.Client, dklb string) (bool, string) {
	for _, delay := range verifyDelays {
		if delay > 0 {
			time.Sleep(delay)
		}
		resp, err := client.DKStatus(dklb)
		if err != nil || fmt.Sprint(resp["code"]) != okCode {
			continue
		}
		data, _ := resp["data"].(map[string]any)
		if sfydk, _ := data["sfydk"].(bool); sfydk {
			dksj, _ := data["dksj"].(string)
			return true, dksj
		}
	}
	return false, ""
}

func submitAt(client *zhxg.Client, data map[string]any, dklb string, p buildings.Point, name, window string) Outcome {
	dkbc, _ := data["dkbc"].(string)
	res, err := client.SubmitDK(p.Lon, p.Lat, dkbc, name)
	if err != nil {
		return Outcome{Status: "failed", Message: fmt.Sprintf("提交失败：%v", err), Window: window, DKDZ: name}
	}
	if fmt.Sprint(res["code"]) != okCode {
		msg, _ := res["message"].(string)
		if msg == "" {
			msg = fmt.Sprint(res)
		}
		return Outcome{Status: "failed", Message: "提交失败：" + msg, Window: window, DKDZ: name}
	}
	if confirmed, dksj := confirmSubmit(client, dklb); confirmed {
		if dksj == "" {
			dksj = "已确认"
		}
		return Outcome{Status: "success", Message: fmt.Sprintf("打卡成功（%s）", dksj), DKSJ: dksj, Window: window, DKDZ: name}
	}
	return Outcome{
		Status:  "failed",
		Message: "提交已返回成功，但复核尚未查到已打卡记录，请稍后运行 --status 确认",
		Window:  window,
		DKDZ:    name,
	}
}

func Run(username, password string, st state.AccountState, statusOnly bool, passwordProvider func() string) (Outcome, state.AccountState, error) {
	current := st
	client, err := zhxg.NewClient(current.Casual, current.Token, current.Cookies)
	if err != nil {
		return Outcome{}, current, err
	}

	dklb := dklbForType(current.LX)
	if client.Token == "" {
		if err := loginWithFallback(client, username, password, passwordProvider); err != nil {
			return Outcome{}, current, err
		}
		persistClient(&current, client)
	}

	var resp map[string]any
	var code string
	for attempt := range 2 {
		resp, dklb, err = queryStatus(client, dklb, &current)
		if err != nil {
			return Outcome{}, current, err
		}
		code = fmt.Sprint(resp["code"])
		if code == okCode || code == noTaskCode {
			break
		}
		if !isAuthCode(code) || attempt == 1 {
			break
		}
		if err := loginWithFallback(client, username, password, passwordProvider); err != nil {
			return Outcome{}, current, err
		}
		persistClient(&current, client)
	}

	if code == noTaskCode {
		return Outcome{Status: "no_task", Message: "今日无需打卡", DKDZ: current.DKDZ}, current, nil
	}
	if code != okCode {
		return Outcome{Status: "failed", Message: fmt.Sprintf("业务接口返回异常：%v", resp), DKDZ: current.DKDZ}, current, nil
	}

	data, _ := resp["data"].(map[string]any)
	window, _ := data["dksjfw"].(string)
	if window == "" {
		window = current.DKSJFW
	} else {
		current.DKSJFW = window
	}
	if data["lx"] != nil && fmt.Sprint(data["lx"]) != "" {
		current.LX = fmt.Sprint(data["lx"])
	}
	persistClient(&current, client)

	if sfydk, _ := data["sfydk"].(bool); sfydk {
		dksj, _ := data["dksj"].(string)
		shown := dksj
		if shown == "" {
			shown = "—"
		}
		return Outcome{
			Status:  "skipped",
			Message: fmt.Sprintf("今日已打卡（%s）", shown),
			DKSJ:    dksj,
			Window:  window,
			DKDZ:    current.DKDZ,
		}, current, nil
	}

	if kdk, _ := data["kdk"].(bool); !kdk {
		reason, _ := data["bkyy"].(string)
		if reason == "" {
			reason = "未知原因"
		}
		trimmed := strings.TrimRight(strings.TrimSpace(reason), "。！!")
		if trimmed == "您无需打卡" || trimmed == "无需打卡" {
			return Outcome{Status: "no_task", Message: "今日无需打卡", Window: window, DKDZ: current.DKDZ}, current, nil
		}
		status := "failed"
		if outsideWindow(data) {
			status = "waiting"
		}
		return Outcome{Status: status, Message: "当前不可打卡：" + reason, Window: window, DKDZ: current.DKDZ}, current, nil
	}

	if statusOnly {
		return Outcome{
			Status:  "waiting",
			Message: "今日尚未打卡，当前处于可打卡时段",
			Window:  window,
			DKDZ:    current.DKDZ,
		}, current, nil
	}

	lx := current.LX
	if data["lx"] != nil && fmt.Sprint(data["lx"]) != "" {
		lx = fmt.Sprint(data["lx"])
	}
	if lx == "3" {
		coord := buildings.Base()
		if current.JD != nil && current.WD != nil {
			coord = buildings.Point{Lon: *current.JD, Lat: *current.WD}
		} else {
			current.JD, current.WD = &coord.Lon, &coord.Lat
		}
		target := buildings.Scatter(coord, jitterMeters)
		name := recentDZ(client)
		if name == "" {
			name = current.DKDZ
		}
		if name == "" {
			name = otherDefaultDKDZ
		}
		return submitAt(client, data, dklb, target, name, window), current, nil
	}

	var coord buildings.Point
	var location map[string]any
	hasCoord := false
	saveCoord := false

	if current.JD != nil && current.WD != nil {
		cached := buildings.Point{Lon: *current.JD, Lat: *current.WD}
		if resp, err := client.CheckLocation(cached.Lon, cached.Lat, dklb); err == nil {
			if locData, ok := resp["data"].(map[string]any); ok {
				location = locData
				if canDk, _ := locData["canDk"].(bool); canDk {
					coord = cached
					hasCoord = true
					saveCoord = true
				}
			}
		}
	}

	if !hasCoord {
		measuredCoord, schoolName, measured, source, err := buildings.ForStudent(client, current.DKDZ, dklb)
		if err != nil {
			return Outcome{}, current, err
		}
		coord = measuredCoord
		hasCoord = true
		location = measured
		saveCoord = source != "base_accepted"
		if schoolName != "" {
			current.DKDZ = schoolName
		}
	}

	if yxMc, _ := location["yxMc"].(string); yxMc != "" {
		current.DKDZ = yxMc
	}
	if saveCoord {
		current.JD, current.WD = &coord.Lon, &coord.Lat
	}

	if canDk, _ := location["canDk"].(bool); !hasCoord || !canDk {
		msg, _ := location["msg"].(string)
		if msg == "" {
			msg, _ = location["reason"].(string)
		}
		if msg == "" {
			msg = "—"
		}
		yxMc, _ := location["yxMc"].(string)
		if yxMc == "" {
			yxMc = "?"
		}
		dist := "?"
		if location["pcMi"] != nil {
			dist = fmt.Sprint(location["pcMi"])
		}
		fullMsg := fmt.Sprintf("位置校验未通过：%s（距 %s %s 米）", msg, yxMc, dist)
		if lx == "2" {
			fullMsg += "；留校学生外出时请在学校 App 申请外出打卡"
		}
		return Outcome{Status: "failed", Message: fullMsg, Window: window, DKDZ: current.DKDZ}, current, nil
	}

	target := jitterCoord(client, coord, dklb, jitterMeters)
	name, _ := location["yxMc"].(string)
	if name == "" {
		name = current.DKDZ
	}
	return submitAt(client, data, dklb, target, name, window), current, nil
}

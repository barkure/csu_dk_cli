package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"csu_dk_cli/internal/checkin"
	"csu_dk_cli/internal/state"
)

func readLine(prompt string) string {
	fmt.Print(prompt)
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

func isTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func main() {
	var username string
	var password string
	var statusOnly bool
	var logout bool

	flag.StringVar(&username, "u", "", "学号")
	flag.StringVar(&username, "username", "", "学号")
	flag.StringVar(&password, "p", "", "密码（留空则在需要时交互输入）")
	flag.StringVar(&password, "password", "", "密码（留空则在需要时交互输入）")
	flag.BoolVar(&statusOnly, "status", false, "仅查询今日打卡状态与时段，不提交打卡")
	flag.BoolVar(&logout, "logout", false, "清除本地缓存的登录态和定位信息")
	flag.Parse()

	store := &state.Store{Path: state.DefaultPath()}

	if logout {
		target := strings.TrimSpace(username)
		if store.Clear(target) {
			if target == "" {
				target = "全部账号"
			}
			fmt.Printf("已清除本地状态缓存（%s）\n", target)
		} else {
			fmt.Println("没有可清除的本地状态缓存")
		}
		return
	}

	username = strings.TrimSpace(username)
	if username == "" {
		username = store.LastUsername()
	}
	if username == "" && isTTY() {
		username = readLine("学号：")
	}
	if username == "" {
		fmt.Fprintln(os.Stderr, "错误：未提供学号。请使用 -u/--username 或在交互终端中输入。")
		os.Exit(1)
	}

	passwordProvider := func() string {
		if !isTTY() {
			return ""
		}
		return readLine("密码：")
	}

	outcome, updated, err := checkin.Run(username, password, store.Load(username), statusOnly, passwordProvider)
	if err != nil {
		fmt.Fprintf(os.Stderr, "失败：%v\n", err)
		os.Exit(1)
	}

	_ = store.Save(username, updated)

	parts := []string{outcome.Message}
	if outcome.DKDZ != "" {
		parts = append(parts, "地点："+outcome.DKDZ)
	}
	if outcome.Window != "" {
		parts = append(parts, "学校时段："+outcome.Window)
	}
	fmt.Println(strings.Join(parts, " | "))
	os.Exit(outcome.ExitCode())
}

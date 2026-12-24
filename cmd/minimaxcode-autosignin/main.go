package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"minimaxcode-autosignin/internal/config"
	"minimaxcode-autosignin/internal/logger"
	"minimaxcode-autosignin/internal/minimax"
	"minimaxcode-autosignin/internal/notify"
	"minimaxcode-autosignin/internal/oauth"
	"minimaxcode-autosignin/internal/runner"
)

const (
	exitOK          = 0
	exitError       = 1
	exitAuthExpired = 2
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage()
		return exitError
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[0] {
	case "-h", "--help", "help":
		printUsage()
		return exitOK
	case "login", "signin", "status", "refresh":
		log := logger.New("logs")
		defer func() { _ = log.Close() }()

		var code int
		switch args[0] {
		case "login":
			code = cmdLogin(ctx, log, args[1:])
		case "signin":
			code = cmdSignin(ctx, log, args[1:])
		case "status":
			code = cmdStatus(ctx, log, args[1:])
		case "refresh":
			code = cmdRefresh(ctx, log, args[1:])
		}
		log.Info("命令 %s 执行结束 (exit_code=%d)", args[0], code)
		return code
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n\n", args[0])
		printUsage()
		return exitError
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `MiniMax Code 自动签到工具

用法:
  minimaxcode-autosignin <command> [flags]

子命令:
  login    通过 OAuth 设备码授权登录；不传 -c 仅打印 refresh_token，传 -c 则自动写入/更新该 YAML 配置文件
  signin   执行每日签到（幂等）；-c 支持单个 YAML 文件或目录（遍历目录内所有 *.yaml/*.yml）
  status   查询账号 7 天签到进度与今日可领状态（只读）
  refresh  手动刷新一次 refresh_token 并原子写回配置文件

退出码:
  0  全部成功（含今日已签到）
  1  配置、网络或接口异常
  2  存在账号登录凭据已失效，需要重新执行 login

示例:
  minimaxcode-autosignin login
  minimaxcode-autosignin login -c configs/alice.yaml
  minimaxcode-autosignin signin -c configs/alice.yaml
  minimaxcode-autosignin signin -c configs/
  minimaxcode-autosignin status -c configs/
  minimaxcode-autosignin refresh -c configs/alice.yaml`)
}

// initializeLoginClientIdentity writes the account-static client fingerprint at
// login time. Existing uuid/device_id/user_id values are preserved.
func initializeLoginClientIdentity(ctx context.Context, log *logger.Logger, cfgPath, region, agentOrigin, accessToken string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("reload config after saving auth: %w", err)
	}
	if err := config.EnsureClientIdentity(cfgPath, cfg); err != nil {
		return fmt.Errorf("write client identity: %w", err)
	}
	if strings.TrimSpace(cfg.Client.UserID) != "" {
		log.Info("客户端身份已初始化 (uuid=%s, device_id=%s)", cfg.Client.UUID, cfg.Client.DeviceID)
		return nil
	}

	apiClient := minimax.NewClient(agentOrigin, region, nil)
	apiClient.SetProfile(minimax.ClientProfile{UUID: cfg.Client.UUID, DeviceID: cfg.Client.DeviceID})
	uid, uidErr := apiClient.GetUserID(ctx, accessToken)
	if uidErr != nil {
		log.Warn("客户端设备标识已写入，但获取 user_id 失败（后续请求将不带 user_id）: %v", uidErr)
		return nil
	}
	uid = strings.TrimSpace(uid)
	if uid == "" {
		log.Warn("客户端设备标识已写入，但用户资料接口未返回 user_id（后续请求将不带 user_id）")
		return nil
	}
	cfg.Client.UserID = uid
	if err := config.SaveClientIdentity(cfgPath, cfg.Client, region); err != nil {
		log.Warn("获取到 user_id 但写回配置失败（后续请求将不带 user_id）: %v", err)
		return nil
	}
	log.Info("客户端身份已初始化 (uuid=%s, device_id=%s, user_id=%s)", cfg.Client.UUID, cfg.Client.DeviceID, cfg.Client.UserID)
	return nil
}

func cmdLogin(ctx context.Context, log *logger.Logger, args []string) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	cfgPath := fs.String("c", "", "可选：将登录获得的凭据写入/更新到指定 YAML 配置文件")
	region := fs.String("region", "", "账号区域：cn（默认）或 en；若传入已存在的 -c 文件且未指定，则沿用文件内 region")
	if err := fs.Parse(args); err != nil {
		return exitError
	}

	resolvedRegion := strings.TrimSpace(*region)
	if resolvedRegion == "" && *cfgPath != "" {
		if existing, err := config.Load(*cfgPath); err == nil {
			if r, rErr := existing.NormalizedRegion(); rErr == nil {
				resolvedRegion = r
			}
		}
	}
	if resolvedRegion == "" {
		resolvedRegion = config.RegionCN
	}

	log.Info("开始执行 login (region=%s, config=%q)", resolvedRegion, *cfgPath)

	endpoints, err := oauth.ResolveEndpoints(resolvedRegion)
	if err != nil {
		log.Error("区域参数错误: %v", err)
		fmt.Fprintf(os.Stderr, "区域参数错误: %v\n", err)
		return exitError
	}

	client := oauth.NewClient(endpoints, nil)
	devAuth, err := client.StartDeviceAuthorization(ctx)
	if err != nil {
		log.Error("发起设备码授权失败: %v", err)
		fmt.Fprintf(os.Stderr, "发起设备码授权失败: %v\n", err)
		return exitError
	}

	log.Info("已获取设备码授权链接 (expires_in=%ds)，等待浏览器确认", int(devAuth.ExpiresIn.Seconds()))
	fmt.Println("请在浏览器中打开以下链接并确认授权：")
	fmt.Printf("  授权链接: %s\n", devAuth.VerificationURIComplete)
	fmt.Printf("  设备码:   %s\n", devAuth.UserCode)
	fmt.Printf("  有效期:   %d 秒\n", int(devAuth.ExpiresIn.Seconds()))
	fmt.Println("等待浏览器确认中...")

	grant, err := client.PollDeviceToken(ctx, devAuth)
	if err != nil {
		log.Error("设备码授权失败: %v", err)
		fmt.Fprintf(os.Stderr, "授权失败: %v\n", err)
		if errors.Is(err, oauth.ErrAuthExpired) {
			return exitAuthExpired
		}
		return exitError
	}

	if *cfgPath != "" {
		auth := config.AuthConfig{
			RefreshToken: grant.RefreshToken,
			AccessToken:  grant.AccessToken,
			ExpiresAt:    grant.ExpiresAt.UTC().Format(time.RFC3339),
		}
		if err := config.SaveAuth(*cfgPath, auth, resolvedRegion); err != nil {
			log.Error("登录成功但写入配置文件失败 (%s): %v", *cfgPath, err)
			fmt.Fprintf(os.Stderr, "登录成功，但写入配置文件失败: %v\n", err)
			fmt.Printf("refresh_token: %s\n", grant.RefreshToken)
			return exitError
		}
		if err := initializeLoginClientIdentity(ctx, log, *cfgPath, resolvedRegion, endpoints.AgentOrigin, grant.AccessToken); err != nil {
			log.Error("登录凭据已写入，但初始化客户端身份失败 (%s): %v", *cfgPath, err)
			fmt.Fprintf(os.Stderr, "登录凭据已写入，但初始化客户端身份失败: %v\n", err)
			return exitError
		}
		log.Info("登录成功并已原子写入 %s (expires_at=%s)", *cfgPath, auth.ExpiresAt)
		fmt.Printf("登录成功！凭据与客户端身份已原子写入: %s（access_token 有效期至 %s）\n",
			*cfgPath, grant.ExpiresAt.Local().Format("2006-01-02 15:04:05"))
		return exitOK
	}

	log.Info("登录成功（未指定 -c，凭据仅输出到终端，expires_at=%s）", grant.ExpiresAt.UTC().Format(time.RFC3339))
	fmt.Println("登录成功！（未指定 -c，凭据未写入磁盘）")
	fmt.Printf("refresh_token: %s\n", grant.RefreshToken)
	fmt.Printf("expires_at:    %s\n", grant.ExpiresAt.UTC().Format(time.RFC3339))
	return exitOK
}

func cmdSignin(ctx context.Context, log *logger.Logger, args []string) int {
	fs := flag.NewFlagSet("signin", flag.ContinueOnError)
	target := fs.String("c", "", "必填：单个账号 YAML 配置文件或配置目录路径")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if strings.TrimSpace(*target) == "" {
		fmt.Fprintln(os.Stderr, "缺少必填参数 -c <配置文件或目录>")
		return exitError
	}

	files, err := config.Discover(*target)
	if err != nil {
		log.Error("加载配置失败 (target=%q): %v", *target, err)
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		return exitError
	}
	log.Info("开始执行 signin (target=%q, accounts=%d)", *target, len(files))

	r := runner.NewWithLogger(nil, log)
	exitCode := exitOK
	for _, f := range files {
		res := r.SigninAccount(ctx, f)
		printSigninOutcome(res)
		if res.Err != nil {
			if errors.Is(res.Err, oauth.ErrAuthExpired) {
				exitCode = exitAuthExpired
			} else if exitCode == exitOK {
				exitCode = exitError
			}
		}
	}
	return exitCode
}

func cmdStatus(ctx context.Context, log *logger.Logger, args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	target := fs.String("c", "", "必填：单个账号 YAML 配置文件或配置目录路径")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if strings.TrimSpace(*target) == "" {
		fmt.Fprintln(os.Stderr, "缺少必填参数 -c <配置文件或目录>")
		return exitError
	}

	files, err := config.Discover(*target)
	if err != nil {
		log.Error("加载配置失败 (target=%q): %v", *target, err)
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		return exitError
	}
	log.Info("开始执行 status (target=%q, accounts=%d)", *target, len(files))

	r := runner.NewWithLogger(nil, log)
	exitCode := exitOK
	for _, f := range files {
		res := r.StatusAccount(ctx, f)
		printStatusOutcome(res)
		if res.Err != nil {
			if errors.Is(res.Err, oauth.ErrAuthExpired) {
				exitCode = exitAuthExpired
			} else if exitCode == exitOK {
				exitCode = exitError
			}
		}
	}
	return exitCode
}

func cmdRefresh(ctx context.Context, log *logger.Logger, args []string) int {
	fs := flag.NewFlagSet("refresh", flag.ContinueOnError)
	target := fs.String("c", "", "必填：单个账号 YAML 配置文件或配置目录路径")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if strings.TrimSpace(*target) == "" {
		fmt.Fprintln(os.Stderr, "缺少必填参数 -c <配置文件或目录>")
		return exitError
	}

	files, err := config.Discover(*target)
	if err != nil {
		log.Error("加载配置失败 (target=%q): %v", *target, err)
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		return exitError
	}
	log.Info("开始执行 refresh (target=%q, accounts=%d)", *target, len(files))

	r := runner.NewWithLogger(nil, log)
	exitCode := exitOK
	for _, f := range files {
		res := r.RefreshAccount(ctx, f)
		if res.Err != nil {
			fmt.Fprintf(os.Stderr, "[%s] 刷新失败: %v\n", res.AccountName, res.Err)
			if errors.Is(res.Err, oauth.ErrAuthExpired) {
				exitCode = exitAuthExpired
			} else if exitCode == exitOK {
				exitCode = exitError
			}
			continue
		}
		fmt.Printf("[%s] 刷新成功并已写回 %s（access_token 有效期至 %s）\n",
			res.AccountName, res.ConfigPath, res.ExpiresAt.Local().Format("2006-01-02 15:04:05"))
	}
	return exitCode
}

func printSigninOutcome(res runner.SigninOutcome) {
	prefix := fmt.Sprintf("[%s]", res.AccountName)
	rotatedNote := ""
	if res.TokenRotated {
		rotatedNote = "（已刷新并写回新 Token）"
	}

	creditNote := ""
	if summary := res.CreditBalance.Summary(); summary != "" {
		creditNote = fmt.Sprintf("，当前积分余额: %s", summary)
	}

	switch res.Event {
	case notify.EventSigninSuccess:
		expStr := ""
		if !res.ExpireAt.IsZero() {
			expStr = fmt.Sprintf("，有效期至 %s", res.ExpireAt.Local().Format("2006-01-02 15:04:05"))
		}
		fmt.Printf("%s 签到成功：第 %d/7 天，获得 +%d 积分（连续 %d 天%s）%s%s\n",
			prefix, res.DayNo, res.Points, res.StreakDays, expStr, creditNote, rotatedNote)
	case notify.EventAlreadySigned:
		fmt.Printf("%s 今日已签到：第 %d/7 天（连续 %d 天），幂等跳过%s%s\n",
			prefix, res.DayNo, res.StreakDays, creditNote, rotatedNote)
	case notify.EventAuthExpired:
		fmt.Fprintf(os.Stderr, "%s 登录凭据已失效，请重新执行 login: %v\n", prefix, res.Err)
	default:
		fmt.Fprintf(os.Stderr, "%s 签到失败: %v\n", prefix, res.Err)
	}

	if res.CreditErr != nil {
		fmt.Fprintf(os.Stderr, "%s 查询积分余额失败（不影响签到）: %v\n", prefix, res.CreditErr)
	}
	if res.NotifyErr != nil {
		fmt.Fprintf(os.Stderr, "%s 钉钉推送失败: %v\n", prefix, res.NotifyErr)
	}
}

func printStatusOutcome(res runner.StatusOutcome) {
	if res.Err != nil {
		fmt.Fprintf(os.Stderr, "[%s] 查询失败: %v\n", res.AccountName, res.Err)
		return
	}

	rotatedNote := ""
	if res.TokenRotated {
		rotatedNote = "（已刷新并写回新 Token）"
	}
	creditPart := ""
	if summary := res.CreditBalance.Summary(); summary != "" {
		creditPart = fmt.Sprintf(" | 当前积分余额: %s", summary)
	}
	fmt.Printf("[%s] 区域: %s | 连续签到: %d 天%s%s\n",
		res.AccountName, strings.ToUpper(res.Region), res.Panel.StreakDays(), creditPart, rotatedNote)
	if res.CreditErr != nil {
		fmt.Fprintf(os.Stderr, "[%s] 查询积分余额失败: %v\n", res.AccountName, res.CreditErr)
	}

	for _, d := range res.Panel.SortedDays() {
		todayMark := "  "
		if d.IsToday {
			todayMark = "->"
		}
		bonus := ""
		if d.BonusPoints > 0 {
			bonus = fmt.Sprintf(" (+%d 额外)", d.BonusPoints)
		}
		fmt.Printf("  %s 第 %d 天: %4d 积分%s  [%s]\n", todayMark, d.DayNo, d.Points, bonus, formatStatusTag(d.Status))
	}
}

func formatStatusTag(s minimax.DayStatus) string {
	return s.String()
}

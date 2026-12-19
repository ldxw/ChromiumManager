package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 可选数据面：把 ss/vmess/vless/trojan/hysteria2/hy2/tuic 等加密协议，
// 经 sing-box / Xray 转成 127.0.0.1 上的普通 HTTP 入口，再交给 Chromium
// 的 --proxy-server。二进制默认不随包分发，用户从后台一键下载到 DATA_DIR/bin。
// sing-box/Xray 均为 GPL-3.0 独立可执行文件，不静态链接、不进默认镜像。

const (
	dataplaneSingboxPathSettingKey = "dataplane_singbox_path"
	dataplaneXrayPathSettingKey    = "dataplane_xray_path"

	singboxEngine = "sing-box"
	xrayEngine    = "xray"

	singboxRepo = "SagerNet/sing-box"
	xrayRepo    = "XTLS/Xray-core"

	maxBinaryDownloadBytes = 120 << 20 // 120MB，防止异常响应把内存吃光
)

// 解压后单文件上限，防 gzip/zip 解压炸弹。用变量便于测试临时调小。
var maxExtractedBinBytes int64 = 256 << 20

var (
	errDataplaneNotInstalled = errors.New("数据面二进制未安装")
	versionRe                = regexp.MustCompile(`\bv?(\d+\.\d+\.\d+(?:[.-][0-9A-Za-z]+)*)\b`)
	validateSeq              atomic.Uint64
)

// dataplaneStatus 是后台展示的单个引擎状态。
type dataplaneStatus struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
	Path      string `json:"path"`
	Source    string `json:"source"`
}

func normalizeEngine(engine string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "sing-box", "singbox", "sb":
		return singboxEngine, nil
	case "xray", "xray-core":
		return xrayEngine, nil
	default:
		return "", fmt.Errorf("未知的数据面引擎: %q", engine)
	}
}

func binFileName(engine string) string {
	name := engine
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// resolveBin 返回二进制路径与来源（backend / env / bundled）。
// 优先级：后台设置路径 > 环境变量 > DATA_DIR/bin 下的自装路径。
func resolveBin(engine string) (string, string) {
	settingKey, envKey := dataplaneSingboxPathSettingKey, "SINGBOX_BIN"
	if engine == xrayEngine {
		settingKey, envKey = dataplaneXrayPathSettingKey, "XRAY_BIN"
	}
	if p := strings.TrimSpace(mcpSettingGet(settingKey)); p != "" {
		return p, "backend"
	}
	if p := strings.TrimSpace(os.Getenv(envKey)); p != "" {
		return p, "env"
	}
	return filepath.Join(dataDir, "bin", binFileName(engine)), "bundled"
}

var scrubbedEnvPrefixes = []string{
	"ADMIN_", "MCP_", "CDP_", "VNC_", "RDP_", "MANAGER_INTERNAL_", "FP_VNC_", "CM_",
}

// scrubbedEnv 剔除凭据类环境变量再交给子进程，避免数据面二进制读到来宾凭据。
func scrubbedEnv() []string {
	env := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		upper := strings.ToUpper(key)
		drop := false
		for _, prefix := range scrubbedEnvPrefixes {
			if strings.HasPrefix(upper, prefix) {
				drop = true
				break
			}
		}
		if !drop {
			env = append(env, kv)
		}
	}
	return env
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

func parseVersion(out string) string {
	if m := versionRe.FindStringSubmatch(out); len(m) >= 2 {
		return m[1]
	}
	return firstLine(out)
}

// probeBinaryVersion 运行 <bin> version 解析版本号。
func probeBinaryVersion(binPath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, "version")
	cmd.Env = scrubbedEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("探测版本失败: %w (%s)", err, firstLine(string(out)))
	}
	return parseVersion(string(out)), nil
}

// getDataplaneStatus 查询单个引擎的安装状态与版本。
func getDataplaneStatus(engine string) dataplaneStatus {
	path, source := resolveBin(engine)
	st := dataplaneStatus{Path: path, Source: source}
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return st
	}
	st.Installed = true
	if v, err := probeBinaryVersion(path); err == nil {
		st.Version = v
	}
	return st
}

func releaseURL(engine, ver string) string {
	goos, goarch := runtime.GOOS, runtime.GOARCH
	if engine == xrayEngine {
		// Xray 资产命名与 sing-box 不同：Xray-linux-64.zip / Xray-linux-arm64-v8a.zip /
		// Xray-windows-64.zip / Xray-macos-arm64-v8a.zip，不是 Linux-AMD64 这种写法。
		asset := ""
		switch goos {
		case "linux":
			asset = map[string]string{"amd64": "linux-64", "386": "linux-32", "arm64": "linux-arm64-v8a"}[goarch]
		case "windows":
			asset = map[string]string{"amd64": "windows-64", "386": "windows-32", "arm64": "windows-arm64-v8a"}[goarch]
		case "darwin":
			asset = map[string]string{"amd64": "macos-64", "arm64": "macos-arm64-v8a"}[goarch]
		}
		if asset == "" {
			return ""
		}
		return fmt.Sprintf("https://github.com/%s/releases/download/v%s/Xray-%s.zip", xrayRepo, ver, asset)
	}
	if goos == "windows" {
		if goarch != "amd64" && goarch != "arm64" && goarch != "386" {
			return ""
		}
		return fmt.Sprintf("https://github.com/%s/releases/download/v%s/sing-box-%s-windows-%s.zip", singboxRepo, ver, ver, goarch)
	}
	return fmt.Sprintf("https://github.com/%s/releases/download/v%s/sing-box-%s-%s-%s.tar.gz", singboxRepo, ver, ver, goos, goarch)
}

// dataplaneClient 按后台代理配置构造下载用的 http.Client。
func dataplaneClient() (*http.Client, error) {
	return dataplaneHTTPClient(mcpSettingGet(dataplaneProxySettingKey))
}

func fetchLatestVersion(engine string) (string, error) {
	repo := singboxRepo
	if engine == xrayEngine {
		repo = xrayRepo
	}
	url := "https://api.github.com/repos/" + repo + "/releases/latest"
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "ChromiumManager")
	req.Header.Set("Accept", "application/vnd.github+json")
	client, err := dataplaneClient()
	if err != nil {
		return "", fmt.Errorf("查询最新版本失败: %w", err)
	}
	client.Timeout = 20 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("查询最新版本失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("查询最新版本返回 HTTP %d", resp.StatusCode)
	}
	var body struct {
		TagName string `json:"tag_name"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("解析版本响应失败: %w", err)
	}
	tag := strings.TrimPrefix(strings.TrimSpace(body.TagName), "v")
	if tag == "" {
		return "", fmt.Errorf("GitHub 未返回版本号: %s", body.Message)
	}
	return tag, nil
}

func downloadAsset(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ChromiumManager")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBinaryDownloadBytes))
	if err != nil {
		return nil, fmt.Errorf("读取下载内容失败: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("下载内容为空")
	}
	return data, nil
}

func extractFromTarGz(data []byte, want string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("解压 gzip 失败: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取 tar 失败: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg || filepath.Base(hdr.Name) != want {
			continue
		}
		out, err := io.ReadAll(io.LimitReader(tr, maxExtractedBinBytes+1))
		if err != nil {
			return nil, fmt.Errorf("提取 %s 失败: %w", want, err)
		}
		if int64(len(out)) > maxExtractedBinBytes {
			return nil, fmt.Errorf("解压出的 %s 超过 %dMB 上限", want, maxExtractedBinBytes>>20)
		}
		return out, nil
	}
	return nil, fmt.Errorf("压缩包内没有 %s", want)
}

func extractFromZip(data []byte, want string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("解压 zip 失败: %w", err)
	}
	alt := strings.TrimSuffix(want, ".exe")
	for _, f := range zr.File {
		base := filepath.Base(f.Name)
		if base != want && base != alt {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("打开 %s 失败: %w", base, err)
		}
		out, err := io.ReadAll(io.LimitReader(rc, maxExtractedBinBytes+1))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("提取 %s 失败: %w", base, err)
		}
		if int64(len(out)) > maxExtractedBinBytes {
			return nil, fmt.Errorf("解压出的 %s 超过 %dMB 上限", base, maxExtractedBinBytes>>20)
		}
		return out, nil
	}
	return nil, fmt.Errorf("压缩包内没有 %s", want)
}

func extractBinary(engine string, data []byte) ([]byte, error) {
	if engine == xrayEngine {
		return extractFromZip(data, binFileName(xrayEngine))
	}
	if runtime.GOOS == "windows" {
		return extractFromZip(data, binFileName(singboxEngine))
	}
	return extractFromTarGz(data, singboxEngine)
}

// atomicReplace 把已在同目录的临时文件原子替换到目标。
func atomicReplace(tmpPath, dest string) error {
	return os.Rename(tmpPath, dest)
}

// installBinary 下载、解压、探活并原子安装二进制，返回落盘路径。
// ver 为空时取 GitHub 最新 release；失败时保留原有二进制不动。
func installBinary(engine, ver string) (string, error) {
	engine, err := normalizeEngine(engine)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(ver) == "" {
		ver, err = fetchLatestVersion(engine)
		if err != nil {
			return "", err
		}
	}
	ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
	direct := releaseURL(engine, ver)
	if direct == "" {
		return "", fmt.Errorf("不支持的平台: %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	client, err := dataplaneClient()
	if err != nil {
		return "", fmt.Errorf("下载代理配置无效: %w", err)
	}
	// 每个候选独立超时，单个死镜像超时后快速切下一个，不让整轮被一个源拖死。
	// 总超时仍由外层 context 约束，perSource 只用于单个源的下载阶段。
	const perSource = 25 * time.Second
	candidates := releaseCandidateURLs(direct)
	var tried []string
	var binBytes []byte
	for _, url := range candidates {
		srcCtx, srcCancel := context.WithTimeout(context.Background(), perSource)
		data, derr := downloadAsset(srcCtx, client, url)
		srcCancel()
		if derr == nil {
			var xerr error
			binBytes, xerr = extractBinary(engine, data)
			if xerr == nil {
				break
			}
			derr = xerr
		}
		tried = append(tried, fmt.Sprintf("%s: %v", url, derr))
	}
	if binBytes == nil {
		return "", fmt.Errorf("所有下载源均失败:\n%s", strings.Join(tried, "\n"))
	}

	binDir := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		return "", err
	}
	pattern := ".dataplane-bin-*"
	if runtime.GOOS == "windows" {
		pattern += ".exe"
	}
	tmp, err := os.CreateTemp(binDir, pattern)
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(binBytes); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0755); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if _, err := probeBinaryVersion(tmpName); err != nil {
		return "", fmt.Errorf("下载的 %s 无法通过探活: %w", engine, err)
	}

	dest := filepath.Join(binDir, binFileName(engine))
	if err := atomicReplace(tmpName, dest); err != nil {
		return "", fmt.Errorf("安装二进制失败: %w", err)
	}
	log.Printf("[DataPlane] 已安装 %s %s -> %s", engine, ver, dest)
	return dest, nil
}

// uninstallBinary 删除自装的二进制（不动后台/环境变量指定的外部路径）。
func uninstallBinary(engine string) error {
	engine, err := normalizeEngine(engine)
	if err != nil {
		return err
	}
	path := filepath.Join(dataDir, "bin", binFileName(engine))
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	return os.Remove(path)
}

// checkConfig 跑 <engine> 的配置校验子命令，失败时回传 stderr 摘要。
func checkConfig(engine, cfgPath string) error {
	engine, err := normalizeEngine(engine)
	if err != nil {
		return err
	}
	binPath, _ := resolveBin(engine)
	if _, err := os.Stat(binPath); err != nil {
		return errDataplaneNotInstalled
	}
	args := []string{"check", "-c", cfgPath}
	if engine == xrayEngine {
		args = []string{"run", "-test", "-c", cfgPath}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = scrubbedEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("%s 配置校验超时", engine)
		}
		detail := strings.TrimSpace(string(out))
		if len(detail) > 300 {
			detail = detail[:300]
		}
		return fmt.Errorf("配置未通过 %s 校验: %s", engine, detail)
	}
	return nil
}

// ---- 中继生命周期 ----

type dataPlaneRelay struct {
	cmd     *exec.Cmd
	port    int
	cfgPath string
	engine  string
	// exitCh 在 cmd.Wait() 返回后关闭，是判断进程是否已退出的唯一可靠信号。
	// cmd.ProcessState 在 Wait() 之前恒为 nil，不能用于提前退出检测。
	exitCh     chan struct{}
	mu         sync.Mutex
	stderrTail []string
}

func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func (r *dataPlaneRelay) drainStderr(rc io.Reader) {
	scanner := bufio.NewScanner(rc)
	// 默认 64KB 单行上限太小，二进制输出超长行会让扫描静默停止。
	scanner.Buffer(make([]byte, 0, 4096), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if len(line) > 240 {
			line = line[:240]
		}
		r.mu.Lock()
		r.stderrTail = append(r.stderrTail, line)
		if len(r.stderrTail) > 8 {
			r.stderrTail = r.stderrTail[len(r.stderrTail)-8:]
		}
		r.mu.Unlock()
	}
}

func (r *dataPlaneRelay) stderrSummary() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.stderrTail) == 0 {
		return "no stderr"
	}
	return strings.Join(r.stderrTail[len(r.stderrTail)-2:], "; ")
}

func (r *dataPlaneRelay) waitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprintf("%d", r.port))
	for time.Now().Before(deadline) {
		select {
		case <-r.exitCh:
			return fmt.Errorf("中继进程提前退出 (%s)", r.stderrSummary())
		default:
		}
		conn, err := net.DialTimeout("tcp", addr, 250*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("中继端口 %d 就绪超时 (%s)", r.port, r.engine)
}

func (r *dataPlaneRelay) stop() {
	if r.cmd.Process != nil {
		select {
		case <-r.exitCh:
			// 进程已退出，无需 kill。
		default:
			r.cmd.Process.Kill()
			select {
			case <-r.exitCh:
			case <-time.After(2 * time.Second):
			}
		}
	}
	os.Remove(r.cfgPath)
}

// startDataPlaneRelay 启动本地中继，返回交给 --proxy-server 的 HTTP 地址与幂等 cleanup。
// 依赖 buildRelayConfig（singbox.go，由协议解析阶段提供）。
func startDataPlaneRelay(raw string, seed int32) (string, func(), error) {
	port, err := allocateLoopbackPort()
	if err != nil {
		return "", nil, err
	}
	engine, cfg, err := buildRelayConfig(port, raw)
	if err != nil {
		return "", nil, err
	}

	cfgPath := filepath.Join(dataDir, "relay", fmt.Sprintf("relay-%d-%d.json", seed, port))
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0700); err != nil {
		return "", nil, err
	}
	if err := writeMCPEncKeyFile(cfgPath, cfg); err != nil {
		return "", nil, fmt.Errorf("写中继配置失败: %w", err)
	}
	if err := checkConfig(engine, cfgPath); err != nil {
		os.Remove(cfgPath)
		return "", nil, err
	}

	binPath, _ := resolveBin(engine)
	cmd := exec.Command(binPath, "run", "-c", cfgPath)
	cmd.Env = scrubbedEnv()
	cmd.Dir = dataDir
	stderr, err := cmd.StderrPipe()
	if err != nil {
		os.Remove(cfgPath)
		return "", nil, err
	}

	relay := &dataPlaneRelay{cmd: cmd, port: port, cfgPath: cfgPath, engine: engine, exitCh: make(chan struct{})}
	go relay.drainStderr(stderr)
	if err := cmd.Start(); err != nil {
		os.Remove(cfgPath)
		return "", nil, fmt.Errorf("启动中继失败: %w", err)
	}
	// Wait 必须在 Start 后立即启动：它既回收子进程避免僵尸，又关闭 exitCh
	// 作为进程退出的唯一可靠信号，供 waitReady/stop 判断。
	go func() {
		cmd.Wait()
		close(relay.exitCh)
	}()
	if err := relay.waitReady(4500 * time.Millisecond); err != nil {
		relay.stop()
		return "", nil, err
	}

	var once sync.Once
	cleanup := func() { once.Do(relay.stop) }
	log.Printf("[DataPlane] 中继就绪 %s (%s, port %d)", relay.relayURL(), engine, port)
	return relay.relayURL(), cleanup, nil
}

func (r *dataPlaneRelay) relayURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", r.port)
}

// validateProxyDataPlane 保存前校验：装了对应二进制时用真实 check 验证配置，
// 未装时只做前面的语法校验（validateProxyURL 已跑过）。
func validateProxyDataPlane(raw string) error {
	scheme := proxySchemeOf(raw)
	if !needsDataPlane(scheme) {
		return nil
	}
	engine, cfg, err := buildRelayConfig(19999, raw)
	if err != nil {
		return err
	}
	path, _ := resolveBin(engine)
	if _, err := os.Stat(path); err != nil {
		// 二进制未装时沿用语法校验，不算保存失败。
		return nil
	}
	// 每个并发保存请求用唯一路径，避免 A 的配置覆盖 / defer 删除 B 正在校验的文件。
	cfgName := fmt.Sprintf("validate-%d-%d-%d.json", os.Getpid(), time.Now().UnixNano(), validateSeq.Add(1))
	cfgPath := filepath.Join(dataDir, "relay", cfgName)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0700); err != nil {
		log.Printf("[DataPlane] 跳过校验（无法建配置目录）: %v", err)
		return nil
	}
	if err := writeMCPEncKeyFile(cfgPath, cfg); err != nil {
		log.Printf("[DataPlane] 跳过校验（写配置失败）: %v", err)
		return nil
	}
	defer os.Remove(cfgPath)
	return checkConfig(engine, cfgPath)
}

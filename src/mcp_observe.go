package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"
	"strings"
	"text/tabwriter"
)

// observe 工具：给模型返回当前视口内可交互元素的稳定引用（@e1..@eN），
// 以及可选的离屏 SoM（Set-of-Mark）编号截图。
//
// 硬性约束：所有页面数据只通过 Runtime.evaluate 读取，表达式只读不写；
// 编号框画在 CDP 截图返回的位图上，绝不往页面 DOM 注入任何标注元素或脚本。

// init 把 observe 纳入绑定 key 白名单。该工具 schema 不设 required、id 可省，
// 绑定 key 下由 resolveTarget 落到绑定配置，故同时加入 bindingIDOptional。
func init() {
	bindingAllowedTools["observe"] = true
	bindingIDOptional["observe"] = true
}

// observeElement 是从页面读回的一个可交互元素（坐标为视口 CSS 像素）。
type observeElement struct {
	Tag   string  `json:"tag"`
	Text  string  `json:"text"`
	Aria  string  `json:"aria"`
	Place string  `json:"placeholder"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
}

type observeViewport struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	DPR    float64 `json:"dpr"`
}

type observeResult struct {
	Viewport observeViewport `json:"viewport"`
	Total    int             `json:"total"`
	Elements []observeElement `json:"elements"`
}

// observeJS 里唯一的占位符是 %d（maxElements），其余不含 % 字符。
// 只读：querySelectorAll + getBoundingClientRect + getComputedStyle + 属性读取，
// 不修改 DOM、不注册事件、不写任何全局变量。
const observeJS = `(() => {
  const MAX = %d;
  const sel = [
    'a[href]', 'button', 'input', 'select', 'textarea',
    '[role="button"]', '[role="link"]', '[role="tab"]', '[role="menuitem"]',
    '[contenteditable="true"]', '[contenteditable=""]',
    '[tabindex]:not([tabindex="-1"])'
  ].join(',');
  const vw = window.innerWidth, vh = window.innerHeight;
  const out = [];
  const nodes = Array.from(document.querySelectorAll(sel));
  let total = 0;
  for (const el of nodes) {
    if (el.disabled || el.closest('[inert]')) continue;
    const cs = getComputedStyle(el);
    if (cs.display === 'none' || cs.visibility === 'hidden' || parseFloat(cs.opacity || '1') === 0) continue;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) continue;
    // offsetParent 为 null 通常意味着不可见；fixed/absolute 例外（弹窗、悬浮按钮）。
    if (el.offsetParent === null && cs.position !== 'fixed' && cs.position !== 'absolute') continue;
    // 完全在视口外的元素不参与编号。
    if (r.bottom <= 0 || r.right <= 0 || r.top >= vh || r.left >= vw) continue;
    total++;
    if (out.length >= MAX) continue;
    const isInput = (el instanceof HTMLInputElement) || (el instanceof HTMLTextAreaElement);
    const isPwd = (el instanceof HTMLInputElement) && el.type === 'password';
    let t = '';
    if (isInput && !isPwd) t = el.value || '';
    if (!t) t = el.innerText || el.textContent || '';
    t = String(t).replace(/\s+/g, ' ').trim().slice(0, 120);
    const aria = el.getAttribute('aria-label') || '';
    const ph = el.getAttribute('placeholder') || '';
    const role = el.getAttribute('role') || '';
    let tag = el.tagName.toLowerCase();
    if (role) tag += '[' + role + ']';
    const label = t || aria || ph || el.getAttribute('title') || '';
    out.push({tag:tag, text:label, aria:aria, placeholder:ph,
              x:r.left, y:r.top, w:r.width, h:r.height});
  }
  return JSON.stringify({
    viewport:{width:vw, height:vh, dpr:(window.devicePixelRatio || 1)},
    total:total, elements:out
  });
})()`

func registerObserveTools(s *mcpServer) {
	// 有意不设 required：绑定 key 时 id 可省，由 resolveTarget 解析。
	s.tools["observe"] = mcpTool{
		Name: "observe",
		Description: "观察当前视口内的可交互元素（链接/按钮/输入框/可编辑区等），" +
			"按 DOM 顺序给出稳定引用 @e1..@eN。mode=compact 只回元素表；" +
			"mode=som 额外回一张在离屏副本上画了编号框的截图（不改页面 DOM）；" +
			"mode=raw 回原始截图。后续可用 click/fill/eval_js 操作这些元素。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":          map[string]any{"type": "string", "description": "配置 _id；绑定 key 时可省"},
				"mode":        map[string]any{"type": "string", "enum": []string{"compact", "som", "raw"}, "description": "默认 compact"},
				"maxElements": map[string]any{"type": "integer", "description": "最多返回多少元素，10-150，默认 80"},
			},
		},
		Handler: toolObserve,
	}
}

func toolObserve(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		ID          string `json:"id"`
		Mode        string `json:"mode"`
		MaxElements int    `json:"maxElements"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}

	mode := strings.ToLower(strings.TrimSpace(a.Mode))
	if mode == "" {
		mode = "compact"
	}
	if mode != "compact" && mode != "som" && mode != "raw" {
		return nil, fmt.Errorf("mode 只能是 compact / som / raw，收到：%s", a.Mode)
	}

	maxEl := a.MaxElements
	if maxEl == 0 {
		maxEl = 80
	}
	if maxEl < 10 {
		maxEl = 10
	}
	if maxEl > 150 {
		maxEl = 150
	}

	profileID, err := resolveTarget(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	// 与其余浏览器工具一致：观察也占用租约，别人接管或人工接管时不得读取页面。
	if err := checkLease(profileID, leaseOwner(ctx)); err != nil {
		return nil, err
	}
	sess, err := getCDPSession(profileID)
	if err != nil {
		return nil, err
	}

	// 页面侧只读采集。
	text, err := evalString(*sess, fmt.Sprintf(observeJS, maxEl))
	if err != nil {
		resetSession(profileID)
		return nil, err
	}
	var res observeResult
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		return nil, fmt.Errorf("解析元素观察结果失败：%v", err)
	}
	if res.Viewport.Width <= 0 || res.Viewport.Height <= 0 {
		return nil, errors.New("读不到视口信息，请确认页面已加载")
	}

	if mode == "compact" {
		return formatObserveText(res), nil
	}

	// som / raw：走现有会话截一张视口图，不在页面上画任何东西。
	shotCtx, cancel := cdpCtx(cdpScreenshotMax)
	defer cancel()
	raw, err := sess.call(shotCtx, "Page.captureScreenshot", map[string]any{"format": "png"})
	if err != nil {
		resetSession(profileID)
		return nil, err
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &shot); err != nil {
		return nil, fmt.Errorf("解析截图结果失败：%v", err)
	}
	if shot.Data == "" {
		return nil, errors.New("截图返回空数据")
	}

	out := shot.Data
	if mode == "som" {
		out, err = drawSoM(shot.Data, res)
		if err != nil {
			return nil, err
		}
	}

	url, title, _ := currentPageInfo(*sess)
	imgTitle := title
	if mode == "som" {
		// mcpImageResult 的 Title 会进 text content，借它给出 @eN ↔ N 映射。
		imgTitle = fmt.Sprintf("SoM 编号映射 %s | %s", somMapping(len(res.Elements)), title)
	}

	imgBytes := 0
	if decoded, derr := base64.StdEncoding.DecodeString(out); derr == nil {
		imgBytes = len(decoded)
	}
	return mcpImageResult{
		Data:     out,
		MimeType: "image/png",
		URL:      url,
		Title:    imgTitle,
		Bytes:    imgBytes,
	}, nil
}

// formatObserveText 生成 compact 模式的表格文本。
func formatObserveText(res observeResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "视口: %d x %d CSS 像素 (DPR %g)\n",
		int(math.Round(res.Viewport.Width)), int(math.Round(res.Viewport.Height)), res.Viewport.DPR)
	fmt.Fprintf(&b, "视口内可交互元素: %d 个", res.Total)
	if len(res.Elements) < res.Total {
		fmt.Fprintf(&b, "，显示前 %d 个", len(res.Elements))
	}
	b.WriteString("\n\n")

	tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "引用\t标签\t文本\t位置(x,y)\t尺寸(w x h)")
	for i, el := range res.Elements {
		text := strings.NewReplacer("\t", " ", "\n", " ", "\r", "").Replace(el.Text)
		if text == "" {
			text = "-"
		}
		if r := []rune(text); len(r) > 40 {
			text = string(r[:40]) + "…"
		}
		fmt.Fprintf(tw, "@e%d\t%s\t%s\t(%.0f, %.0f)\t%.0f x %.0f\n",
			i+1, el.Tag, text, el.X, el.Y, el.W, el.H)
	}
	_ = tw.Flush()
	if len(res.Elements) == 0 {
		b.WriteString("（未找到视口内可交互元素）\n")
	}
	b.WriteString("\n提示: 用 @eN 引用元素；click/fill/select 可用其 selector，或交给 eval_js 处理。\n")
	return b.String()
}

// somMapping 生成 "@e1=1 @e2=2 ..." 的显式映射，放进图片结果的文本里。
func somMapping(n int) string {
	parts := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		parts = append(parts, fmt.Sprintf("@e%d=%d", i, i))
	}
	if len(parts) == 0 {
		return "（无元素）"
	}
	return strings.Join(parts, " ")
}

// ---- 离屏 SoM 绘制（纯标准库，无新增依赖） ----

// 5x7 点阵数字字模，'1' 为前景像素。
var digitFont = [10][7]string{
	{"01110", "10001", "10011", "10101", "11001", "10001", "01110"}, // 0
	{"00100", "01100", "00100", "00100", "00100", "00100", "01110"}, // 1
	{"01110", "10001", "00001", "00010", "00100", "01000", "11111"}, // 2
	{"11110", "00001", "00001", "01110", "00001", "00001", "11110"}, // 3
	{"00010", "00110", "01010", "10010", "11111", "00010", "00010"}, // 4
	{"11111", "10000", "11110", "00001", "00001", "10001", "01110"}, // 5
	{"00110", "01000", "10000", "11110", "10001", "10001", "01110"}, // 6
	{"11111", "00001", "00010", "00100", "01000", "01000", "01000"}, // 7
	{"01110", "10001", "10001", "01110", "10001", "10001", "01110"}, // 8
	{"01110", "10001", "10001", "01111", "00001", "00010", "01100"}, // 9
}

// 编号框配色，按元素序号循环取。
var somPalette = []color.RGBA{
	{255, 56, 56, 255}, {255, 145, 0, 255}, {255, 234, 0, 255}, {0, 200, 83, 255},
	{0, 176, 255, 255}, {82, 109, 255, 255}, {171, 71, 188, 255}, {255, 82, 148, 255},
}

var (
	somLabelBG = color.RGBA{17, 17, 17, 235}
	somLabelFG = color.RGBA{255, 255, 255, 255}
)

// drawSoM 在截图位图的副本上画编号框 + 数字标签，返回新的 base64 PNG。
// 输入图来自 CDP，与页面的 DOM 完全无关。
func drawSoM(b64 string, res observeResult) (string, error) {
	pngBytes, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", fmt.Errorf("解码截图失败：%v", err)
	}
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return "", fmt.Errorf("解码 PNG 失败：%v", err)
	}
	bounds := src.Bounds()
	img := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(img, img.Bounds(), src, bounds.Min, draw.Src)

	// 用截图实际尺寸 / CSS 视口尺寸换算，自动兼容 DPR 与四舍五入误差。
	sx := float64(bounds.Dx()) / res.Viewport.Width
	sy := float64(bounds.Dy()) / res.Viewport.Height

	for i, el := range res.Elements {
		n := i + 1
		x0 := int(math.Round(el.X * sx))
		y0 := int(math.Round(el.Y * sy))
		x1 := int(math.Round((el.X + el.W) * sx))
		y1 := int(math.Round((el.Y + el.H) * sy))
		clampBounds(img.Bounds(), &x0, &y0, &x1, &y1)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		c := somPalette[i%len(somPalette)]
		strokeRect(img, x0, y0, x1, y1, 2, c)

		scale := 2
		if x1-x0 < 30 || y1-y0 < 24 {
			scale = 1
		}
		digits := len(strconv.Itoa(n))
		labelW := (digits*6-1)*scale + 4
		labelH := 7*scale + 4
		lx, ly := x0, y0
		if lx+labelW > img.Bounds().Dx() {
			lx = img.Bounds().Dx() - labelW
		}
		if ly+labelH > img.Bounds().Dy() {
			ly = img.Bounds().Dy() - labelH
		}
		if lx < 0 {
			lx = 0
		}
		if ly < 0 {
			ly = 0
		}
		fillRect(img, lx, ly, labelW, labelH, somLabelBG)
		drawNumber(img, lx+2, ly+2, n, scale, somLabelFG)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", fmt.Errorf("编码 SoM 截图失败：%v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func clampBounds(b image.Rectangle, x0, y0, x1, y1 *int) {
	if *x0 < b.Min.X {
		*x0 = b.Min.X
	}
	if *y0 < b.Min.Y {
		*y0 = b.Min.Y
	}
	if *x1 > b.Max.X {
		*x1 = b.Max.X
	}
	if *y1 > b.Max.Y {
		*y1 = b.Max.Y
	}
}

func fillRect(img *image.RGBA, x0, y0, w, h int, c color.RGBA) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			img.Set(x, y, c) // Set 对越界坐标是空操作，无需额外裁剪。
		}
	}
}

func strokeRect(img *image.RGBA, x0, y0, x1, y1, thickness int, c color.RGBA) {
	fillRect(img, x0, y0, x1-x0, thickness, c)
	fillRect(img, x0, y1-thickness, x1-x0, thickness, c)
	fillRect(img, x0, y0, thickness, y1-y0, c)
	fillRect(img, x1-thickness, y0, thickness, y1-y0, c)
}

// drawNumber 用点阵字模在 (x, y) 画十进制数字 n，scale 为像素放大倍数。
func drawNumber(img *image.RGBA, x, y, n, scale int, c color.RGBA) {
	for _, ch := range strconv.Itoa(n) {
		d := int(ch - '0')
		if d < 0 || d >= 10 {
			continue
		}
		for row, bits := range digitFont[d] {
			for col := 0; col < len(bits); col++ {
				if bits[col] == '1' {
					fillRect(img, x+col*scale, y+row*scale, scale, scale, c)
				}
			}
		}
		x += 6 * scale // 5 列字宽 + 1 列间距
	}
}

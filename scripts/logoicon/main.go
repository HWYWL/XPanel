//	xpanel-logoicon：按一套几何参数现场画 logo，输出各种尺寸的 PNG、Windows .ico
//	和一张对照预览图。这样 16px 的图标也是按几何重新算的，不是把 512 缩下去，
//	小尺寸的描边、圆角不会糊成一团。
//
//	go run . -out ../../src/web/assets -ico ../../packaging/windows/xpanel.ico
//	go run . -ohos ../../harmony/AppScope/resources/base/media   # 鸿蒙图标
//
// 设计与 E:\GitHub\XTerm 的图标同族：深色圆角方片 + 双色 X + 底部一条状态条。
// 差别在 XPanel 把自己的第三笔（底部条）拆成三段数据栅格，颜色走品牌蓝。
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

const canvas = 1024.0

type rgba struct{ r, g, b, a float64 }

func hex(s uint32, a float64) rgba {
	return rgba{float64(s>>16&0xff) / 255, float64(s>>8&0xff) / 255, float64(s&0xff) / 255, a}
}

func (c rgba) over(d rgba) rgba { // c 盖在 d 上
	oa := c.a + d.a*(1-c.a)
	if oa == 0 {
		return rgba{}
	}
	return rgba{
		(c.r*c.a + d.r*d.a*(1-c.a)) / oa,
		(c.g*c.a + d.g*d.a*(1-c.a)) / oa,
		(c.b*c.a + d.b*d.a*(1-c.a)) / oa,
		oa,
	}
}

func mix(a, b rgba, t float64) rgba {
	t = clamp(t, 0, 1)
	return rgba{a.r + (b.r-a.r)*t, a.g + (b.g-a.g)*t, a.b + (b.b-a.b)*t, a.a + (b.a-a.a)*t}
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ---- 几何 ----

type pt struct{ x, y float64 }

const (
	tileX, tileY, tileW, tileH, tileR = 100.0, 100.0, 824.0, 824.0, 192.0
	strokeW                           = 92.0
	barY, barH, barR                  = 658.0, 58.0, 29.0
)

var (
	colTileTop = hex(0x34383F, 1)
	colTileBot = hex(0x191B1E, 1)
	colWhite   = hex(0xE9EBEF, 1)
	colBlueTop = hex(0x6AA8FF, 1)
	colBlueBot = hex(0x2563EB, 1)

	x1a, x1b = pt{352, 308}, pt{672, 590} // 浅色一笔
	x2a, x2b = pt{352, 590}, pt{672, 308} // 品牌蓝一笔

	// zoom=1 是网页/窗口那版（四周留 100px）；鸿蒙桌面图标用铺满画布的放大版，
	// 见 -ohos。-zoom 只影响采样坐标，几何常量本身不动。
	zoom = 1.0

	// square 为真时跳过圆角裁剪，整幅铺满（商店上传的直角图标，见 -square）。
	square bool

	bars = []struct {
		x, w, a float64
	}{
		{388, 118, 1.00},
		{522, 62, 0.62},
		{600, 36, 0.32},
	}
)

func inRound(x, y, rx, ry, w, h, r float64) bool {
	cx, cy := rx+w/2, ry+h/2
	qx := math.Abs(x-cx) - (w/2 - r)
	qy := math.Abs(y-cy) - (h/2 - r)
	if qx < 0 {
		qx = 0
	}
	if qy < 0 {
		qy = 0
	}
	return math.Hypot(qx, qy) <= r
}

func inCapsule(x, y float64, a, b pt, w float64) bool {
	dx, dy := b.x-a.x, b.y-a.y
	l2 := dx*dx + dy*dy
	t := clamp(((x-a.x)*dx+(y-a.y)*dy)/l2, 0, 1)
	return math.Hypot(x-(a.x+t*dx), y-(a.y+t*dy)) <= w/2
}

func blueAt(x, y float64) rgba {
	t := ((x - 352) / 320 / 2) + ((590 - y) / 282 / 2)
	return mix(colBlueTop, colBlueBot, t)
}

// sample 返回 1024 坐标系上某点的最终颜色（已按图层合成）。
func sample(x, y float64) rgba {
	if zoom != 1 {
		// 以画面中心为基准放大/缩小整套几何：鸿蒙桌面图标要铺满画布，
		// 而默认那版四周留 100px 留白，不放大就比同屏其他图标小一圈。
		x = canvas/2 + (x-canvas/2)/zoom
		y = canvas/2 + (y-canvas/2)/zoom
	}
	var c rgba
	if square {
		// 直角落版：圆角以外也铺满底色，四角不透明，给平台自己加 Mask 圆角
		c = mix(colTileTop, colTileBot, (y-tileY)/tileH)
	} else if inRound(x, y, tileX, tileY, tileW, tileH, tileR) {
		c = mix(colTileTop, colTileBot, (y-tileY)/tileH)
	}
	if c.a == 0 {
		return c
	}
	if inCapsule(x, y, x1a, x1b, strokeW) {
		c = colWhite.over(c)
	}
	if inCapsule(x, y, x2a, x2b, strokeW) {
		c = blueAt(x, y).over(c)
	}
	for _, b := range bars {
		if inRound(x, y, b.x, barY, b.w, barH, barR) {
			bc := blueAt(x, barY)
			bc.a = b.a
			c = bc.over(c)
		}
	}
	return c
}

// render 用 4x4 超采样把矢量形状变成位图，S 决定的只是采样密度。
func render(size int) *image.NRGBA {
	const ss = 4
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	scale := canvas / float64(size)
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var sr, sg, sb, sa float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/ss) * scale
					y := (float64(py) + (float64(sy)+0.5)/ss) * scale
					c := sample(x, y)
					sr += c.r * c.a
					sg += c.g * c.a
					sb += c.b * c.a
					sa += c.a
				}
			}
			// 逐样本按 alpha 加权平均：先累加预乘值，最后再除回总 alpha（直通 alpha）
			n := float64(ss * ss)
			rgb := rgba{r: sr / n, g: sg / n, b: sb / n, a: sa / n}
			if rgb.a > 0 {
				rgb.r, rgb.g, rgb.b = rgb.r/rgb.a, rgb.g/rgb.a, rgb.b/rgb.a
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: to8(rgb.r), G: to8(rgb.g), B: to8(rgb.b), A: to8(rgb.a),
			})
		}
	}
	return img
}

func to8(v float64) uint8 {
	return uint8(clamp(math.Round(v*255), 0, 255))
}

func encode(img image.Image) []byte {
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, img); err != nil {
		log.Fatalf("png 编码失败: %v", err)
	}
	return buf.Bytes()
}

// writeICO 写 Vista 之后的标准格式：目录 + 每项一段 PNG。
func writeICO(path string, imgs map[int][]byte, order []int) error {
	var buf bytes.Buffer
	hdr := make([]byte, 6)
	binary.LittleEndian.PutUint16(hdr[2:], 1) // 1 = icon
	binary.LittleEndian.PutUint16(hdr[4:], uint16(len(order)))
	buf.Write(hdr)
	offset := 6 + 16*len(order)
	for _, s := range order {
		e := make([]byte, 16)
		w := s
		if s >= 256 {
			w = 0
		}
		e[0], e[1] = byte(w), byte(w)
		e[2] = 0
		e[3] = 0
		binary.LittleEndian.PutUint16(e[4:], 1)
		binary.LittleEndian.PutUint16(e[6:], 32)
		binary.LittleEndian.PutUint32(e[8:], uint32(len(imgs[s])))
		binary.LittleEndian.PutUint32(e[12:], uint32(offset))
		offset += len(imgs[s])
		buf.Write(e)
	}
	for _, s := range order {
		buf.Write(imgs[s])
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// sheet 出一张对照图：两行（浅底 / 灰底），每行 256/128/64/32/24/16。
func sheet(path string) error {
	sizes := []int{256, 128, 64, 48, 32, 24, 16}
	pad := 28
	rowH := 256 + pad*2
	w := pad
	for _, s := range sizes {
		w += s + pad
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, rowH*2+40))
	bgLight := color.NRGBA{255, 255, 255, 255}
	bgGray := color.NRGBA{238, 240, 244, 255}
	draw.Draw(img, img.Bounds(), &image.Uniform{bgLight}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, rowH+20, w, rowH*2+40), &image.Uniform{bgGray}, image.Point{}, draw.Src)
	for row := 0; row < 2; row++ {
		x := pad
		for _, s := range sizes {
			ic := render(s)
			y := row*(rowH+20) + pad + (256-s)/2
			draw.Draw(img, image.Rect(x, y, x+s, y+s), ic, image.Point{}, draw.Over)
			x += s + pad
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func main() {
	out := flag.String("out", "", "PNG 输出目录（写 logo.png 与 logo-<n>.png）")
	ico := flag.String("ico", "", "生成的 .ico 路径")
	ohos := flag.String("ohos", "", "鸿蒙图标目录（写 app_icon.png 与 startIcon.png，1024×1024）")
	sq := flag.String("square", "", "商店上传用直角图标 1024×1024（四角铺满、不透明，平台再蒙圆角）")
	prev := flag.String("preview", "", "尺寸对照预览图路径")
	flag.Parse()
	if *out == "" && *ico == "" && *ohos == "" && *prev == "" && *sq == "" {
		fmt.Fprintln(os.Stderr, "用法: go run . -out <dir> -ico <file.ico> -ohos <dir> -square <file.png> -preview <file.png>")
		os.Exit(2)
	}
	cache := map[int][]byte{}
	get := func(s int) []byte {
		if b, ok := cache[s]; ok {
			return b
		}
		b := encode(render(s))
		cache[s] = b
		return b
	}
	if *out != "" {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			log.Fatal(err)
		}
		for _, s := range []int{16, 24, 32, 48, 64, 128, 256, 512} {
			name := fmt.Sprintf("logo-%d.png", s)
			if err := os.WriteFile(filepath.Join(*out, name), get(s), 0o644); err != nil {
				log.Fatal(err)
			}
		}
		// 窗口图标兜底用这张（Wails 从内存里解 PNG）
		if err := os.WriteFile(filepath.Join(*out, "logo.png"), get(512), 0o644); err != nil {
			log.Fatal(err)
		}
	}
	if *ico != "" {
		order := []int{16, 24, 32, 48, 64, 128, 256}
		imgs := map[int][]byte{}
		for _, s := range order {
			imgs[s] = get(s)
		}
		if err := writeICO(*ico, imgs, order); err != nil {
			log.Fatal(err)
		}
	}
	if *ohos != "" {
		if err := os.MkdirAll(*ohos, 0o755); err != nil {
			log.Fatal(err)
		}
		// 桌面图标：铺满画布。鸿蒙会按系统模板再裁圆角，图里自带的那圈留白会让
		// 图标比同屏其他应用小一圈，所以把 824 的方块放大到 1024（圆角一起变成
		// 238，比例仍是 23%，和系统模板对得上）。
		zoom = canvas / tileW
		appIcon := encode(render(int(canvas)))
		// 启动窗口图标走白底（$color:start_window_background = #FFFFFF），
		// 保持原来那版四周留白的构图，方块不铺满才不显得发闷。
		zoom = 1
		startIcon := encode(render(int(canvas)))
		for name, b := range map[string][]byte{
			"app_icon.png":  appIcon,
			"startIcon.png": startIcon,
		} {
			if err := os.WriteFile(filepath.Join(*ohos, name), b, 0o644); err != nil {
				log.Fatal(err)
			}
		}
	}
	if *sq != "" {
		if err := os.MkdirAll(filepath.Dir(*sq), 0o755); err != nil {
			log.Fatal(err)
		}
		// 与 -ohos 的桌面图标同比例（824 方块放大到 1024），只是不裁圆角
		zoom = canvas / tileW
		square = true
		b := encode(render(int(canvas)))
		square = false
		zoom = 1
		if err := os.WriteFile(*sq, b, 0o644); err != nil {
			log.Fatal(err)
		}
	}
	if *prev != "" {
		if err := sheet(*prev); err != nil {
			log.Fatal(err)
		}
	}
}

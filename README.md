# ZeroDex — Pocket Offline Object Detection Pokédex

**ZeroDex** is an offline, native framebuffer object detection Pokédex built specifically for the **M5Stack CardputerZero** (Raspberry Pi CM0, 320×170 LCD, 46-key `tca8418c` keyboard, 8MP `imx219` camera).

Zero cloud APIs, zero internet required — point, press **Enter**, and identify **80 common COCO object classes** with bounding boxes, Chinese labels, confidence scores, shutter audio, and a collectible scan gallery (`X/80` species).

## Demo

Demo video attached to the [v1.1.0 Release](https://github.com/wwhebian-sudo/ZeroDex/releases/tag/v1.1.0) (`ZeroDex.mp4`).

![Live demo 1](screenshots/01_demo.png) ![Live demo 2](screenshots/02_demo.png)

## Features

- **100% Offline Inference**: `NanoDet-Plus-m 320` ONNX model running on Cortex-A53 via ONNX Runtime **1.17.3** (ARMv8.0-A compatible — avoids Debian trixie `libonnxruntime 1.21.0` `SIGILL` on CM0) in **~350–400 ms** per shot.
- **Fast Camera Startup**: Uses `rpicam-vid` with `--mode 1640:1232:8:P --denoise cdn_off --rotation 180` (cuts first-frame startup from ~5.1s to ~2.1s) and initializes fonts + model in parallel.
- **Smooth Native Rendering**: Pure Go double-buffered `/dev/fb_lcd` (320×170 RGB565) with an integer BT.601 `*image.YCbCr` fast path and dual-font rendering (`DejaVuSans` + `DroidSansFallbackFull`).
- **Sharp Multi-Level Zoom**: `1.0x / 1.5x / 2.0x / 3.0x / 4.0x` centered crop on a `640×340` capture stream — zoomed images are sent directly to the detector.
- **Multi-Item Detection & Gallery**: Non-overlapping bounding-box label pills, full bottom summary bar listing all detected objects, shutter sound via `aplay`, and local history gallery (`~/ZeroDex/history/`).

## Controls (CardputerZero 46-Key Layout)

| View | Key | Action |
|------|-----|--------|
| Live | `Enter` / `Space` | Capture & identify |
| Live | `F` (`↑`) / `=` | Zoom in (`1.0x` → `4.0x`) |
| Live | `X` (`↓`) / `-` | Zoom out |
| Live | `G` / `Tab` | Open Pokédex gallery |
| Live | `Esc` | Exit to launcher |
| Result | `Enter` / `Space` / `R` / `Esc` | Back to viewfinder |
| Result | `G` / `Tab` | Open gallery |
| Gallery | `F` / `Z` / `↑` / `←` | Previous record |
| Gallery | `X` / `C` / `↓` / `→` | Next record |
| Gallery | `Enter` | View full result |
| Gallery | `D` / `Backspace` | Delete record |
| Gallery | `Esc` / `G` | Back to viewfinder |

## Install

Download `zerodex_1.1.0_arm64.deb` from [Releases](https://github.com/wwhebian-sudo/ZeroDex/releases) and install on CardputerZero:

```bash
sudo apt install ./zerodex_1.1.0_arm64.deb
```

Then launch **ZeroDex** from `APPLaunch` (or run `zerodex`).

## Build from Source (Cross-Compile on PC)

```bash
# 1. Go arm64 main app (zero CGo)
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o zerodex .

# 2. Zig C helper (requires onnxruntime_c_api.h v1.21.0 header)
cd c_helper
zig cc -target aarch64-linux-gnu.2.36 -mcpu=cortex_a53 -O2 -o ../zerodex-det zerodex_det.c -ldl -lm
```

Runtime package bundles `nanodet-plus-m_320.onnx` (RangiLyu/NanoDet) and official `libonnxruntime.so.1.17.3` (Microsoft ONNX Runtime, MIT) under `/usr/share/ZeroDex/`.

---

## 中文简介

**ZeroDex** 是专为 **M5Stack CardputerZero**（CM0、320×170 屏、46 键矩阵键盘、`imx219` 8MP 摄像头）打造的**纯离线口袋识物图鉴**：

- **完全离线**：内置 `NanoDet-Plus-m 320`（COCO **80 类中文标签**），使用兼容 Cortex-A53 的 `ONNX Runtime 1.17.3`，单次识别约 **350~400ms**。
- **快速启动**：优化 `rpicam-vid` 为 `1640:1232:8:P` + `cdn_off` + 硬件 `180°` 旋转，首帧启动从 ~5.1s 缩短至 ~2.1s。
- **流畅取景 + 变焦**：纯 Go 直写 `/dev/fb_lcd`（YCbCr 整数直读快路径），支持 **`F`/`X`（↑/↓）实时 `1.0x~4.0x` 变焦**、双字体无方框混排、防重叠检测框与多项结果汇总、快门音效和 `X/80` 图鉴相册。
- **安装**：在 [Releases](https://github.com/wwhebian-sudo/ZeroDex/releases) 下载 `zerodex_1.1.0_arm64.deb`，在设备上执行 `sudo apt install ./zerodex_1.1.0_arm64.deb` 即可。

## License

[MIT](LICENSE)

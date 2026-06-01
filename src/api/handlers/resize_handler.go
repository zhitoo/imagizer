package handlers

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/chai2010/webp"
	"github.com/disintegration/imaging"
)

func loadImageFromRequest(r *http.Request) (image.Image, string, error) {
	err := r.ParseMultipartForm(32 << 20) // 32MB
	if err != nil {
		return nil, "", err
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		return nil, "", err
	}
	defer file.Close()

	img, format, err := image.Decode(file)
	if err != nil {
		return nil, "", err
	}

	return img, normalizeFormat(formatFromPath(header.Filename, format)), nil
}

func ResizeHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	// mode: fit|fill|resize
	mode := strings.ToLower(strings.TrimSpace(q.Get("mode")))
	if mode == "" {
		mode = "fit"
	}
	if mode != "fit" && mode != "fill" && mode != "resize" {
		http.Error(w, "invalid mode (use fit|fill|resize)", http.StatusBadRequest)
		return
	}

	wParam := parseInt(r, "w")
	hParam := parseInt(r, "h")
	if wParam == 0 && hParam == 0 {
		http.Error(w, "at least one of w or h is required", http.StatusBadRequest)
		return
	}

	// quality for JPEG/WEBP (1-100)
	quality := parseInt(r, "q")
	if quality == 0 {
		quality = 80
	}
	if quality < 1 {
		quality = 1
	}
	if quality > 100 {
		quality = 100
	}

	// output format: jpeg|png|gif|webp|auto
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "" {
		format = "auto"
	}

	var img image.Image
	var srcName string
	var err error
	var cachePath string

	// Handle GET (from src) and POST (from file) separately
	if r.Method == http.MethodGet {
		src := strings.TrimSpace(q.Get("src"))
		if src == "" {
			http.Error(w, "missing src parameter", http.StatusBadRequest)
			return
		}

		keyData := fmt.Sprintf("%s|%d|%d|%s|%s|%d", src, wParam, hParam, mode, format, quality)
		hash := fmt.Sprintf("%x", sha1.Sum([]byte(keyData)))

		cacheDir := "cache"
		os.MkdirAll(cacheDir, 0755)
		cachePath = filepath.Join(cacheDir, hash)

		// Check cache
		if info, err := os.Stat(cachePath); err == nil {
			if time.Since(info.ModTime()) > 72*time.Hour {
				_ = os.Remove(cachePath)
			} else {
				http.ServeFile(w, r, cachePath)
				return
			}
		}

		img, srcName, err = loadImage(src)
		if err != nil {
			http.Error(w, fmt.Sprintf("load image: %v", err), http.StatusBadRequest)
			return
		}

	} else if r.Method == http.MethodPost {
		// Read from uploaded file
		img, srcName, err = loadImageFromRequest(r)
		if err != nil {
			http.Error(w, fmt.Sprintf("load image from request: %v", err), http.StatusBadRequest)
			return
		}
		// کش کردن برای آپلود مستقیم منطقی نیست چون شناسه یکتایی (URL) برای درخواست مجدد وجود ندارد
		// پس متغیر cachePath خالی می‌ماند تا در آخر فایل ذخیره نشود.
	} else {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	origBounds := img.Bounds()
	origW := origBounds.Dx()
	origH := origBounds.Dy()

	// If only width or height is provided, keep aspect ratio
	if wParam == 0 {
		wParam = int(float64(hParam) * float64(origW) / float64(origH))
	}
	if hParam == 0 {
		hParam = int(float64(wParam) * float64(origH) / float64(origW))
	}

	var dst *image.NRGBA
	switch mode {
	case "fit":
		dst = imaging.Fit(img, wParam, hParam, imaging.Lanczos)
	case "fill":
		dst = imaging.Fill(img, wParam, hParam, imaging.Center, imaging.Lanczos)
	case "resize":
		dst = imaging.Resize(img, wParam, hParam, imaging.Lanczos)
	}

	// Decide output format
	encFmt := detectOutputFormat(format, srcName)
	buf := &bytes.Buffer{}
	var contentType string

	switch encFmt {
	case "jpeg":
		contentType = "image/jpeg"
		err = jpeg.Encode(buf, dst, &jpeg.Options{Quality: quality})
	case "png":
		contentType = "image/png"
		err = png.Encode(buf, dst)
	case "gif":
		contentType = "image/gif"
		err = gif.Encode(buf, dst, nil)
	case "webp":
		contentType = "image/webp"
		err = webp.Encode(buf, dst, &webp.Options{Quality: float32(quality)})
	default:
		http.Error(w, "unsupported output format", http.StatusBadRequest)
		return
	}

	if err != nil {
		http.Error(w, fmt.Sprintf("encode %s: %v", encFmt, err), http.StatusInternalServerError)
		return
	}

	// Write cache ONLY if cachePath is set (i.e. it was a GET request)
	if cachePath != "" {
		if err := os.WriteFile(cachePath, buf.Bytes(), 0644); err != nil {
			log.Printf("warning: could not write cache file: %v", err)
		}
	}

	// Basic caching headers (client/proxy)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Original-Size", fmt.Sprintf("%dx%d", origW, origH))
	w.Header().Set("X-Output-Size", fmt.Sprintf("%dx%d", dst.Bounds().Dx(), dst.Bounds().Dy()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func loadImage(src string) (image.Image, string, error) {
	// Remote URL
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		client := &http.Client{Timeout: 20 * time.Second}
		resp, err := client.Get(src)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("upstream status %d", resp.StatusCode)
		}
		img, format, err := image.Decode(resp.Body)
		if err != nil {
			return nil, "", err
		}
		return img, normalizeFormat(formatFromURL(src, format)), nil
	}

	// Local file path (absolute or relative). Prevent directory traversal by cleaning.
	clean := filepath.Clean(src)
	f, err := os.Open(clean)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	img, format, err := image.Decode(f)
	if err != nil {
		return nil, "", err
	}
	return img, normalizeFormat(formatFromPath(clean, format)), nil
}

func detectOutputFormat(reqFormat, srcName string) string {
	if reqFormat != "auto" {
		switch reqFormat {
		case "jpeg", "jpg":
			return "jpeg"
		case "png":
			return "png"
		case "gif":
			return "gif"
		case "webp":
			return "webp"
		}
	}
	// default: same as input format
	if ext := strings.ToLower(filepath.Ext(srcName)); ext != "" {
		switch ext {
		case ".jpg", ".jpeg":
			return "jpeg"
		case ".png":
			return "png"
		case ".gif":
			return "gif"
		case ".webp":
			return "webp"
		}
	}
	return "jpeg"
}

func formatFromURL(u, fallback string) string {
	if parsed, err := url.Parse(u); err == nil {
		if ext := strings.ToLower(filepath.Ext(parsed.Path)); ext != "" {
			return ext
		}
	}
	return fallback
}

func formatFromPath(p, fallback string) string {
	if ext := strings.ToLower(filepath.Ext(p)); ext != "" {
		return ext
	}
	return fallback
}

func normalizeFormat(fmt string) string {
	switch strings.ToLower(fmt) {
	case "jpg":
		return "jpeg"
	case "jpeg":
		return "jpeg"
	case "png":
		return "png"
	case "gif":
		return "gif"
	case "webp":
		return "webp"
	default:
		return "jpeg"
	}
}

// parseInt parses a positive int query parameter, returns 0 if missing/invalid.
func parseInt(r *http.Request, key string) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return 0
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 0 {
		return 0
	}
	return i
}

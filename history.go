package main

import (
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type ScanRecord struct {
	ID         string      `json:"id"`
	Timestamp  string      `json:"timestamp"`
	Mode       string      `json:"mode"` // "detect" or "qr"
	ElapsedMS  int         `json:"elapsed_ms"`
	Detections []Detection `json:"detections"`
	CodeText   string      `json:"code_text,omitempty"`
	CodeFormat string      `json:"code_format,omitempty"`
	ImagePath  string      `json:"-"`
	JSONPath   string      `json:"-"`
}

type History struct {
	dir     string
	records []ScanRecord
}

func openHistory() *History {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "/home/hebian"
	}
	dir := filepath.Join(home, "ZeroDex", "history")
	_ = os.MkdirAll(dir, 0o755)
	h := &History{dir: dir}
	h.Reload()
	return h
}

func (h *History) Reload() {
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		return
	}
	var recs []ScanRecord
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		jp := filepath.Join(h.dir, e.Name())
		data, err := os.ReadFile(jp)
		if err != nil {
			continue
		}
		var r ScanRecord
		if err := json.Unmarshal(data, &r); err != nil {
			continue
		}
		r.JSONPath = jp
		r.ImagePath = strings.TrimSuffix(jp, ".json") + ".jpg"
		recs = append(recs, r)
	}
	sort.Slice(recs, func(i, j int) bool {
		return recs[i].ID > recs[j].ID
	})
	h.records = recs
}

func (h *History) Save(img image.Image, rawJPEG []byte, mode string, ms int, dets []Detection, codeText, codeFmt string) ScanRecord {
	now := time.Now()
	id := now.Format("20060102_150405")
	imgPath := filepath.Join(h.dir, id+".jpg")
	jsonPath := filepath.Join(h.dir, id+".json")

	if len(rawJPEG) > 0 {
		_ = os.WriteFile(imgPath, rawJPEG, 0o644)
	} else if img != nil {
		if f, err := os.Create(imgPath); err == nil {
			_ = jpeg.Encode(f, img, &jpeg.Options{Quality: 85})
			_ = f.Close()
		}
	}

	rec := ScanRecord{
		ID:         id,
		Timestamp:  now.Format("01-02 15:04:05"),
		Mode:       mode,
		ElapsedMS:  ms,
		Detections: dets,
		CodeText:   codeText,
		CodeFormat: codeFmt,
		ImagePath:  imgPath,
		JSONPath:   jsonPath,
	}
	if b, err := json.MarshalIndent(rec, "", "  "); err == nil {
		_ = os.WriteFile(jsonPath, b, 0o644)
	}
	h.records = append([]ScanRecord{rec}, h.records...)
	return rec
}

func (h *History) Delete(idx int) {
	if idx < 0 || idx >= len(h.records) {
		return
	}
	r := h.records[idx]
	_ = os.Remove(r.ImagePath)
	_ = os.Remove(r.JSONPath)
	h.records = append(h.records[:idx], h.records[idx+1:]...)
}

func (h *History) UniqueSpecies() int {
	seen := make(map[int]struct{})
	for _, r := range h.records {
		for _, d := range r.Detections {
			seen[d.Cls] = struct{}{}
		}
	}
	return len(seen)
}

func loadJPEGFile(path string) image.Image {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		return nil
	}
	return img
}

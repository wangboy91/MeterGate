package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var spool = "private-assets"

func (r *request) file(id, kind string) string {
	return filepath.Join(spool, fmt.Sprintf("%x.%s", sha256.Sum256(encoded([]string{r.app, r.user, id})), kind))
}
func saveFile(path string, b []byte) error {
	if e := os.MkdirAll(spool, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(spool, "tmp")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func recent(path string) []byte {
	st, e := os.Stat(path)
	if e != nil || time.Since(st.ModTime()) >= time.Hour {
		return nil
	}
	b, _ := os.ReadFile(path)
	return b
}
func cleanup() {
	generated := regexp.MustCompile(`^([0-9a-f]{64}[.](wav|result)|tmp[0-9]+)$`)
	for {
		files, _ := os.ReadDir(spool)
		for _, f := range files {
			if !generated.MatchString(f.Name()) {
				continue
			}
			if st, e := f.Info(); e == nil && !f.IsDir() && time.Since(st.ModTime()) >= time.Hour {
				os.Remove(filepath.Join(spool, f.Name()))
			}
		}
		time.Sleep(5 * time.Minute)
	}
}
func seconds(b []byte) int64 {
	if len(b) <= 44 || len(b)%2 != 0 || string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " || string(b[36:40]) != "data" {
		return 0
	}
	le := binary.LittleEndian
	if int(le.Uint32(b[4:])) != len(b)-8 || le.Uint32(b[16:]) != 16 || le.Uint16(b[20:]) != 1 || le.Uint16(b[22:]) != 1 || le.Uint32(b[24:]) != 16000 || le.Uint32(b[28:]) != 32000 || le.Uint16(b[32:]) != 2 || le.Uint16(b[34:]) != 16 || int(le.Uint32(b[40:])) != len(b)-44 {
		return 0
	}
	return int64(len(b)-44+31999) / 32000
}
func (r *request) upload() any {
	b, e := base64.StdEncoding.DecodeString(str(r.body["wav_base64"]))
	require(e == nil && seconds(b) > 0, 400, "pcm16_mono_16khz_required")
	id := fmt.Sprintf("%x", sha256.Sum256(b))
	check(saveFile(r.file(id, "wav"), b))
	return gin.H{"asset_id": id, "seconds": seconds(b)}
}
func (r *request) audio() any {
	f := r.plan()
	kind := "speech"
	if strings.HasSuffix(r.c.FullPath(), "transcriptions") {
		kind = "transcriptions"
		b := recent(r.file(str(r.body["asset_id"]), "wav"))
		require(seconds(b) > 0, 404, "asset_missing")
		r.body["audio"] = b
	} else {
		input := str(r.body["input"])
		require(input != "" && utf8.RuneCountInString(input) <= 2000, 400, "invalid_input")
		require(r.body["response_format"] == nil || r.body["response_format"] == "mp3", 400, "mp3_only")
	}
	select {
	case r.media <- struct{}{}:
	default:
		panic(problem{429, "media_busy"})
	}
	r.release = func() { <-r.media }
	defer func() {
		if r.release != nil {
			r.release()
		}
	}()
	return r.dispatch(f, str(r.body["model"]), str(r.body["order_id"]), kind, true)
}
func (r *request) sendAudio(p Provider) result {
	var buf bytes.Buffer
	ct := "application/json"
	var units int64
	if p.Kind == "speech" {
		input := str(r.body["input"])
		units = int64(utf8.RuneCountInString(input))
		buf.Write(encoded(gin.H{"model": p.Model, "voice": p.Voices[str(r.body["voice"])], "input": input, "response_format": "mp3"}))
	} else {
		b := r.body["audio"].([]byte)
		units = seconds(b)
		w := multipart.NewWriter(&buf)
		check(w.WriteField("model", p.Model))
		file, e := w.CreateFormFile("file", "input.wav")
		check(e)
		_, e = file.Write(b)
		check(e)
		check(w.Close())
		ct = w.FormDataContentType()
	}
	req, e := http.NewRequest("POST", p.URL, &buf)
	check(e)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+p.secret)
	resp, e := r.client.Do(req)
	if e != nil {
		return result{}
	}
	defer resp.Body.Close()
	res := result{status: resp.StatusCode}
	if res.status != 200 {
		return res
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if e != nil || len(raw) == 0 || len(raw) > 4<<20 {
		return res
	}
	if p.Kind == "speech" {
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), "audio/mpeg") {
			return res
		}
	} else {
		var t struct{ Text string }
		if json.Unmarshal(raw, &t) != nil || t.Text == "" {
			return res
		}
		raw = []byte(t.Text)
	}
	if saveFile(r.file(r.id, "result"), raw) != nil {
		return res
	}
	res.body = gin.H{"task_id": r.id}
	if p.Kind == "transcriptions" {
		res.body["text"] = string(raw)
	}
	res.known = true
	res.input = units
	return res
}
func (r *request) task() any {
	id := r.c.Param("id")
	var state, kind string
	r.atomic(func(u *unit) {
		e := u.row("select state,modality from operations where app=$1 and member=$2 and id=$3 and modality in ('speech','transcriptions')", r.app, r.user, id).Scan(&state, &kind)
		require(e == nil, 404, "missing_task")
	})
	out := gin.H{"state": state, "task_id": id}
	if state == "done" || state == "paid" {
		b := recent(r.file(id, "result"))
		require(len(b) > 0, 410, "expired")
		if kind == "transcriptions" {
			require(r.c.FullPath() != "/v1/assets/:id", 404, "not_audio")
			out["text"] = string(b)
			return out
		}
		if r.c.FullPath() == "/v1/assets/:id" {
			r.c.Data(200, "audio/mpeg", b)
			return nil
		}
		out["asset_id"] = id
	} else {
		require(r.c.FullPath() != "/v1/assets/:id", 404, "not_ready")
	}
	return out
}
func (r *request) download() any { return r.task() }

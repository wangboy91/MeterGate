package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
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
	if r.body["url"] != nil {
		return r.registerAsset()
	}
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
		if r.body["response_format"] == nil {
			r.body["response_format"] = "mp3"
		}
		require(has([]string{"auto", "mp3", "wav", "pcm"}, str(r.body["response_format"])), 400, "invalid_audio_format")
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
	if p.Protocol == "volc-speech" || p.Protocol == "ali-speech" {
		return r.sendVendorSpeech(p)
	}
	var buf bytes.Buffer
	ct := "application/json"
	var units int64
	format := str(r.body["response_format"])
	if format == "" || format == "auto" {
		format = "mp3"
	}
	if p.Kind == "speech" {
		input := str(r.body["input"])
		units = int64(utf8.RuneCountInString(input))
		buf.Write(encoded(gin.H{"model": p.Model, "voice": p.Voices[str(r.body["voice"])], "input": input, "response_format": format}))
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
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), "audio/") && resp.Header.Get("Content-Type") != "application/octet-stream" {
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
	res.spec = format
	return res
}

func (r *request) task() any {
	id := r.c.Param("id")
	validID(id)
	var state, kind, jobState, feature, alias string
	var raw, meta []byte
	r.atomic(func(u *unit) {
		e := u.row("select o.state,j.kind,j.state,j.feature,j.alias,coalesce(j.result,'{}'::jsonb),j.body from media_jobs j join operations o using(app,id) where j.app=$1 and j.member=$2 and j.id=$3", r.app, r.user, id).Scan(&state, &kind, &jobState, &feature, &alias, &raw, &meta)
		if e == pgx.ErrNoRows {
			// Legacy audio tasks are still queryable after migration.
			e = u.row("select state,modality,feature,alias from operations where app=$1 and member=$2 and id=$3 and modality in ('speech','transcriptions')", r.app, r.user, id).Scan(&state, &kind, &feature, &alias)
			jobState = state
			raw = []byte("{}")
			meta = []byte("{}")
		}
		require(e == nil, 404, "missing_task")
	})
	require((len(r.caller.features) == 0 || has(r.caller.features, feature)) && (len(r.caller.aliases) == 0 || has(r.caller.aliases, alias)), 403, "task_denied")
	var out gin.H
	check(json.Unmarshal(raw, &out))
	out["state"] = state
	out["status"] = jobState
	out["task_id"] = id
	out["kind"] = kind
	var body map[string]any
	check(json.Unmarshal(meta, &body))
	ready := state == "done" || state == "paid" || jobState == "billing_review"
	if ready && (kind == "speech" || kind == "transcriptions") && out["assets"] == nil {
		data := recent(r.file(id, "result"))
		require(len(data) > 0, 410, "expired")
		if kind == "transcriptions" {
			out["text"] = string(data)
			require(r.c.FullPath() != "/v1/assets/:id", 404, "not_audio")
			return out
		}
		if r.c.FullPath() == "/v1/assets/:id" {
			format := str(body["response_format"])
			mime := "audio/mpeg"
			if format == "wav" {
				mime = "audio/wav"
			} else if format == "pcm" {
				mime = "application/octet-stream"
			}
			r.c.Data(200, mime, data)
			return nil
		}
		out["asset_id"] = id
	} else if r.c.FullPath() == "/v1/assets/:id" {
		panic(problem{404, "not_ready"})
	}
	return out
}
func (r *request) download() any {
	id := r.c.Param("id")
	validID(id)
	var link string
	e := r.pool.QueryRow(r.c.Request.Context(), "select url from media_assets where app=$1 and member=$2 and id=$3 and expires>now()", r.app, r.user, id).Scan(&link)
	if e == nil {
		require(resultURL(link), 404, "asset_missing")
		r.c.Redirect(302, link)
		return nil
	}
	if e != pgx.ErrNoRows {
		check(e)
	}
	return r.task()
}

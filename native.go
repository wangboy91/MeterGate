package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func nativeNumber(v any, defaultValue int64) json.Number {
	if v == nil {
		return json.Number(string(encoded(defaultValue)))
	}
	return json.Number(string(encoded(integer(v))))
}
func nativeUsage(p Provider, raw map[string]any) map[string]any {
	meta := map[string]any{}
	params := obj(raw["parameters"])
	input := obj(raw["input"])
	switch p.Kind {
	case "image":
		meta["size"] = raw["size"]
		if p.Protocol == "ali-image" {
			meta["size"] = strings.ReplaceAll(str(params["size"]), "*", "x")
		}
		if meta["size"] == nil || meta["size"] == "" {
			meta["size"] = "1024x1024"
		}
		count := raw["n"]
		if p.Protocol == "ali-image" {
			count = params["n"]
		} else if p.Protocol == "volc-image" {
			count = obj(raw["sequential_image_generation_options"])["max_images"]
		}
		meta["count"] = nativeNumber(count, 1)
		meta["output_format"] = "auto"
	case "video":
		duration, resolution, aspect := raw["duration"], raw["resolution"], raw["ratio"]
		if p.Protocol == "ali-video" {
			duration, resolution, aspect = params["duration"], params["resolution"], params["ratio"]
		}
		meta["duration_seconds"] = nativeNumber(duration, 5)
		meta["resolution"] = strings.ToLower(str(resolution))
		meta["aspect_ratio"] = str(aspect)
		if meta["resolution"] == "" {
			meta["resolution"] = "720p"
		}
	case "speech":
		text, voice, format := str(raw["input"]), str(raw["voice"]), str(raw["response_format"])
		if p.Protocol == "volc-speech" {
			params := obj(raw["req_params"])
			text, voice, format = str(params["text"]), str(params["speaker"]), str(obj(params["audio_params"])["format"])
		}
		if p.Protocol == "ali-speech" {
			text, voice, format = str(input["text"]), str(input["voice"]), "wav"
		}
		require(text != "" && len([]rune(text)) <= 10000, 400, "invalid_input")
		knownVoice := false
		for _, actual := range p.Voices {
			if actual == voice {
				knownVoice = true
			}
		}
		require(knownVoice, 400, "voice_denied")
		if format == "" {
			format = "mp3"
		}
		meta["input"] = text
		meta["response_format"] = format
	default:
		panic(problem{400, "native_protocol_unavailable"})
	}
	return meta
}
func (r *request) nativeCall() any {
	require(r.caller.native, 403, "native_key_required")
	supplier := r.c.Param("supplier")
	require(has(r.configuration.apps[r.app].NativeSuppliers, supplier), 403, "native_supplier_denied")
	f := r.plan()
	alias := r.c.GetHeader("X-Model-Alias")
	validID(alias)
	require(len(r.caller.aliases) == 0 || has(r.caller.aliases, alias), 403, "alias_denied")
	raw := r.body
	var chosen string
	var p Provider
	for _, id := range f.Routes[alias] {
		candidate := r.configuration.providers[id]
		if candidate.Supplier != supplier || candidate.Path != r.c.Param("provider_path") || candidate.secret == "" || !has([]string{"image", "video", "speech"}, candidate.Kind) {
			continue
		}
		if !(candidate.Protocol == "volc-speech") && str(raw["model"]) != candidate.Model {
			continue
		}
		if candidate.Protocol == "volc-speech" {
			speaker := str(obj(raw["req_params"])["speaker"])
			matched := false
			for _, v := range candidate.Voices {
				if v == speaker {
					matched = true
				}
			}
			if !matched {
				continue
			}
		}
		if chosen != "" {
			panic(problem{400, "ambiguous_native_model"})
		}
		chosen = id
		p = candidate
	}
	require(chosen != "", 403, "native_route_denied")
	b := billFor(f)
	parent := r.c.GetHeader("X-Order-Id")
	meta := nativeUsage(p, raw)
	meta["model"] = alias
	meta["native_payload"] = raw
	r.body = meta
	r.nativeBody = raw
	select {
	case r.media <- struct{}{}:
		defer func() { <-r.media }()
	default:
		panic(problem{429, "media_busy"})
	}
	var replay gin.H
	r.atomic(func(u *unit) {
		if replay = u.create("call", parent, b.Price, p.Kind, "native"); replay != nil {
			return
		}
		if f.Order {
			var state string
			b, _, state = u.order(parent)
			require(state == "held", 409, "order_required")
		}
		b.validateSpec(p.Kind, specOf(p.Kind, meta))
		price := b.Price
		if b.Order || b.Mode == "meter" {
			price = 0
		}
		u.pin(r.id, alias, b)
		expected := r.expectedMilli(b, p.Kind)
		u.exec("update operations set modality=$3,points=$4,expected_milli=$5 where app=$1 and id=$2", r.app, r.id, p.Kind, price, expected)
		u.admit(f, b, parent, price, expected)
		require(u.reserve(f, p, chosen, 1), 429, "daily_budget")
		u.createMediaJob(alias, p.Kind, chosen, b)
	})
	if replay != nil {
		var raw []byte
		_ = r.pool.QueryRow(r.c.Request.Context(), "select coalesce(native_result,'null'::jsonb) from media_jobs where app=$1 and id=$2", r.app, r.id).Scan(&raw)
		if len(raw) > 0 && string(raw) != "null" {
			r.c.Data(200, "application/json", raw)
			return nil
		}
		replay["task_id"] = r.id
		return replay
	}
	r.captureLog(alias, nil, false)
	r.c.Header("X-MeterGate-Task-Id", r.id)
	return r.execute(f, b, []string{chosen}, true)
}
func (r *request) nativeQuery() any {
	require(r.caller.native, 403, "native_key_required")
	path := r.c.Param("provider_path")
	vendor := path[strings.LastIndex(path, "/")+1:]
	validID(vendor)
	var id, feature, alias, link, state string
	e := r.pool.QueryRow(r.c.Request.Context(), `select id,feature,alias,poll_url,state from media_jobs where app=$1 and member=$2 and supplier=$3 and vendor_id=$4 and native order by created desc limit 1`, r.app, r.user, r.c.Param("supplier"), vendor).Scan(&id, &feature, &alias, &link, &state)
	require(e == nil, 404, "task_not_found")
	u, e := url.Parse(link)
	require(e == nil && u.Path == path, 403, "native_path_denied")
	require((len(r.caller.features) == 0 || has(r.caller.features, feature)) && (len(r.caller.aliases) == 0 || has(r.caller.aliases, alias)), 403, "task_denied")
	if has([]string{"running", "cancel_requested"}, state) {
		r.pollMediaJob(r.app, id)
	}
	var raw []byte
	e = r.pool.QueryRow(r.c.Request.Context(), "select coalesce(native_result,'null'::jsonb) from media_jobs where app=$1 and id=$2 and created>now()-interval '24 hours'", r.app, id).Scan(&raw)
	require(e == nil && len(raw) > 0 && string(raw) != "null", 404, "task_expired")
	r.c.Header("X-MeterGate-Task-Id", id)
	r.c.Data(200, "application/json", raw)
	return nil
}

type relayWriter struct{ r *request }

func (w relayWriter) Write(data []byte) (int, error) {
	n, e := w.r.c.Writer.Write(data)
	w.r.c.Writer.Flush()
	return n, e
}
func (r *request) sendNative(p Provider) result {
	req, e := http.NewRequestWithContext(r.c.Request.Context(), "POST", p.URL, bytes.NewReader(encoded(r.nativeBody)))
	check(e)
	req.Header.Set("Content-Type", "application/json")
	if p.Protocol == "volc-speech" {
		req.Header.Set("X-Api-Key", p.secret)
		req.Header.Set("X-Api-Resource-Id", p.ResourceID)
		req.Header.Set("X-Api-Request-Id", digestToken(r.app + "/" + r.id)[:32])
	} else {
		req.Header.Set("Authorization", "Bearer "+p.secret)
	}
	if p.Protocol == "ali-image" || p.Protocol == "ali-video" {
		req.Header.Set("X-DashScope-Async", "enable")
	}
	if p.Protocol == "ali-speech" && r.c.GetHeader("X-DashScope-SSE") == "enable" {
		req.Header.Set("X-DashScope-SSE", "enable")
	}
	response, e := r.client.Do(req)
	if e != nil {
		return result{}
	}
	defer response.Body.Close()
	res := result{status: response.StatusCode, contentType: response.Header.Get("Content-Type")}
	if res.status == 200 && p.Protocol == "ali-speech" && strings.Contains(res.contentType, "text/event-stream") {
		r.c.Header("Content-Type", res.contentType)
		r.c.Header("X-Accel-Buffering", "no")
		r.c.Status(200)
		relay := io.TeeReader(io.LimitReader(response.Body, 8<<20), relayWriter{r})
		var link string
		var failed bool
		err := readSSE(relay, func(data string) bool {
			var m map[string]any
			d := json.NewDecoder(strings.NewReader(data))
			d.UseNumber()
			if d.Decode(&m) != nil || m["code"] != nil && str(m["code"]) != "" {
				failed = true
				return false
			}
			if v := providerUsage(m); len(v) > 0 {
				res.providerUsage = v
			}
			if n, ok := mediaQuantity(obj(m["usage"]), "characters"); ok {
				res.input, res.known = n, true
			}
			if raw := str(obj(obj(m["output"])["audio"])["url"]); resultURL(raw) {
				link = raw
			}
			return true
		})
		if err == nil && !failed && link != "" {
			res.body = gin.H{"task_id": r.id}
			res.assets = []string{link}
			res.spec = "wav"
		}
		return res
	}
	if res.status == 200 && p.Kind == "speech" && (p.Protocol == "volc-speech" || p.Protocol == "openai-speech") {
		r.c.Header("Content-Type", res.contentType)
		r.c.Header("X-Accel-Buffering", "no")
		r.c.Status(200)
		input := io.TeeReader(io.LimitReader(response.Body, 8<<20+1), relayWriter{r})
		if p.Protocol == "openai-speech" {
			raw, e := io.ReadAll(input)
			if e != nil || len(raw) == 0 || len(raw) > 4<<20 {
				return res
			}
			if saveFile(r.file(r.id, "result"), raw) != nil {
				return res
			}
		} else {
			decoder := json.NewDecoder(input)
			decoder.UseNumber()
			var audio bytes.Buffer
			complete := false
			for {
				var part map[string]any
				if decoder.Decode(&part) != nil {
					break
				}
				code, _ := numeric(part, "code")
				if code == 20000000 {
					complete = true
					break
				}
				if code != 0 {
					return res
				}
				b, e := base64.StdEncoding.DecodeString(str(part["data"]))
				if e != nil || audio.Len()+len(b) > 4<<20 {
					return res
				}
				audio.Write(b)
			}
			if !complete || audio.Len() == 0 || saveFile(r.file(r.id, "result"), audio.Bytes()) != nil {
				return res
			}
		}
		res.input = int64(len([]rune(str(r.body["input"]))))
		res.known = true
		res.spec = specOf("speech", r.body)
		res.body = gin.H{"task_id": r.id}
		return res
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, 2<<20+1))
	if e != nil || len(raw) > 2<<20 {
		return res
	}
	res.raw = raw
	if res.status < 200 || res.status >= 300 {
		return res
	}
	m, ok := decodeMedia(bytes.NewReader(raw))
	if !ok {
		return res
	}
	if p.Kind == "video" || p.Protocol == "ali-image" {
		id := str(m["id"])
		if strings.HasPrefix(p.Protocol, "ali-") {
			id = str(obj(m["output"])["task_id"])
		}
		if valid.MatchString(id) {
			res.pending = true
			res.vendorID = id
		}
		return res
	}
	if p.Protocol == "ali-speech" {
		a := obj(obj(m["output"])["audio"])
		if resultURL(str(a["url"])) {
			res.assets = []string{str(a["url"])}
			res.body = gin.H{"task_id": r.id}
			res.providerUsage = providerUsage(m)
			res.input, res.known = mediaQuantity(obj(m["usage"]), "characters")
			res.spec = "wav"
		}
		return res
	}
	result := mediaResult(p, m, r.body, res.status)
	result.raw = raw
	result.contentType = res.contentType
	return result
}

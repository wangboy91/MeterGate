package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func allowed[T comparable](values []T, value T, defaults []T) bool {
	if len(values) == 0 {
		values = defaults
	}
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func (r *request) supportsMedia(p Provider) bool {
	b := r.body
	switch p.Kind {
	case "speech":
		if p.Voices[str(b["voice"])] == "" {
			return false
		}
		format := str(b["response_format"])
		defaults := []string{"mp3", "wav", "pcm"}
		if p.Protocol == "ali-speech" {
			defaults = []string{"wav"}
		}
		if format == "auto" {
			return true
		}
		if p.Protocol == "ali-speech" && format != "wav" {
			return false
		}
		return allowed(p.Formats, format, defaults)
	case "image":
		if !allowed(p.Sizes, str(b["size"]), []string{"1024x1024", "2048x2048"}) {
			return false
		}
		max := p.MaxCount
		if max == 0 {
			max = 1
		}
		if integer(b["count"]) > max {
			return false
		}
		if len(list(b["reference_images"])) > 0 && (p.Protocol != "volc-image" || !p.ReferenceImages) {
			return false
		}
		format := str(b["output_format"])
		if format == "auto" {
			return true
		}
		if p.Protocol == "volc-image" {
			return allowed(p.Formats, format, []string{"auto"}) && has([]string{"png", "jpeg"}, format)
		}
		return len(p.Formats) == 1 && p.Formats[0] == format
	case "video":
		if !allowed(p.Durations, integer(b["duration_seconds"]), []int64{5}) || !allowed(p.Resolutions, str(b["resolution"]), []string{"720p", "1080p"}) || !allowed(p.Aspects, str(b["aspect_ratio"]), []string{"16:9", "9:16"}) {
			return false
		}
		if b["first_frame"] != nil && (!p.ReferenceImages || p.Protocol != "volc-video") {
			return false
		}
		if b["audio"] != nil && (!p.AudioControl || p.Protocol != "volc-video") {
			return false
		}
	}
	return true
}
func (r *request) generateMedia() any {
	f := r.plan()
	kind := "image"
	if strings.Contains(r.c.FullPath(), "videos") {
		kind = "video"
	}
	b := r.body
	prompt := str(b["prompt"])
	require(strings.TrimSpace(prompt) != "" && len([]rune(prompt)) <= 6000, 400, "invalid_prompt")
	allowedKeys := []string{"model", "prompt", "order_id", "max_points"}
	if kind == "image" {
		allowedKeys = append(allowedKeys, "count", "size", "output_format", "reference_images")
		require(integer(b["count"]) > 0 && integer(b["count"]) <= 8, 400, "invalid_count")
		require(str(b["size"]) != "" && len(str(b["size"])) <= 32, 400, "invalid_size")
		if b["output_format"] == nil {
			b["output_format"] = "auto"
		}
		require(has([]string{"auto", "png", "jpeg", "webp"}, str(b["output_format"])), 400, "invalid_format")
		if v, ok := b["reference_images"]; ok {
			items, array := v.([]any)
			require(array && len(items) <= 4, 400, "invalid_reference")
			for _, item := range items {
				validID(assetID(item))
			}
		}
	} else {
		allowedKeys = append(allowedKeys, "duration_seconds", "resolution", "aspect_ratio", "first_frame", "audio")
		require(integer(b["duration_seconds"]) >= 1 && integer(b["duration_seconds"]) <= 60, 400, "invalid_duration")
		require(has([]string{"480p", "720p", "1080p", "4k"}, str(b["resolution"])) && has([]string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}, str(b["aspect_ratio"])), 400, "invalid_video_spec")
		if v, ok := b["audio"]; ok {
			_, valid := v.(bool)
			require(valid, 400, "invalid_audio")
		}
		if v, ok := b["first_frame"]; ok {
			validID(assetID(v))
		}
	}
	for k := range b {
		require(has(allowedKeys, k), 400, "unsupported_field")
	}
	// Validate ownership before reserving funds or sending externally.
	for _, item := range list(b["reference_images"]) {
		r.assetURL(assetID(item))
	}
	if v := b["first_frame"]; v != nil {
		r.assetURL(assetID(v))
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
	return r.dispatch(f, str(b["model"]), str(b["order_id"]), kind, true)
}
func assetID(item any) string {
	if s, ok := item.(string); ok {
		return s
	}
	return str(obj(item)["asset_id"])
}
func resultURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}
func (r *request) assetURL(id string) string {
	var link string
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	e := r.pool.QueryRow(ctx, "select url from media_assets where app=$1 and member=$2 and id=$3 and kind='image' and expires>now()", r.app, r.user, id).Scan(&link)
	require(e == nil && resultURL(link), 404, "asset_missing")
	return link
}
func (r *request) registerAsset() any {
	raw := str(r.body["url"])
	kind := str(r.body["kind"])
	require(kind == "image" && resultURL(raw), 400, "invalid_asset")
	u, _ := url.Parse(raw)
	host := strings.ToLower(u.Hostname())
	require(net.ParseIP(host) == nil && has(r.configuration.apps[r.app].AssetHosts, host), 403, "asset_host_denied")
	id := "asset-" + digestToken(raw)[:24]
	r.atomic(func(u *unit) {
		u.exec(`insert into media_assets(app,member,id,kind,url,expires) values($1,$2,$3,$4,$5,now()+interval '1 hour') on conflict(app,member,id) do update set expires=excluded.expires`, r.app, r.user, id, kind, raw)
	})
	return gin.H{"asset_id": id, "kind": kind}
}
func metadata(b map[string]any) gin.H {
	result := gin.H{}
	for _, k := range []string{"model", "count", "size", "output_format", "duration_seconds", "resolution", "aspect_ratio", "response_format", "order_id"} {
		if v, ok := b[k]; ok {
			result[k] = v
		}
	}
	return result
}
func (u *unit) createMediaJob(alias, kind, provider string, b billing) {
	p := u.configuration.providers[provider]
	s := u.configuration.document.Suppliers[p.Supplier]
	u.exec(`insert into media_jobs(app,id,member,feature,alias,kind,provider,protocol,credential_cipher,credential_env,supplier,state,body,pricing,provider_snapshot,native)
 values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'submitting',$12,$13,$14,$15)`, u.app, u.id, u.user, u.feature, alias, kind, provider, p.Protocol, s.Ciphertext, s.KeyEnv, p.Supplier, encoded(metadata(u.body)), encoded(b), encoded(p), u.nativeBody != nil)
}
func (u *unit) updateMediaProvider(id string) {
	p := u.configuration.providers[id]
	s := u.configuration.document.Suppliers[p.Supplier]
	u.exec("update media_jobs set provider=$3,protocol=$4,credential_cipher=$5,credential_env=$6,supplier=$7,provider_snapshot=$8,updated=now() where app=$1 and id=$2", u.app, u.id, id, p.Protocol, s.Ciphertext, s.KeyEnv, p.Supplier, encoded(p))
}
func queryURL(p Provider, id string) string {
	validID(id)
	if p.QueryPath != "" {
		if !strings.HasPrefix(p.QueryPath, "/") || strings.HasPrefix(p.QueryPath, "//") || !strings.Contains(p.QueryPath, "{task_id}") {
			panic(problem{400, "invalid_query_path"})
		}
		u, e := url.Parse(p.URL)
		check(e)
		return u.Scheme + "://" + u.Host + strings.ReplaceAll(p.QueryPath, "{task_id}", url.PathEscape(id))
	}
	if p.Protocol == "volc-video" {
		return strings.TrimRight(p.URL, "/") + "/" + url.PathEscape(id)
	}
	u, e := url.Parse(p.URL)
	check(e)
	return u.Scheme + "://" + u.Host + "/api/v1/tasks/" + url.PathEscape(id)
}
func (u *unit) acceptMediaJob(p Provider, id, vendor string) {
	link := queryURL(p, vendor)
	require(secureURL(link), 400, "invalid_poll_url")
	u.exec("update media_jobs set vendor_id=$3,poll_url=$4,state='running',next_poll=now()+interval '15 seconds',updated=now() where app=$1 and id=$2", u.app, u.id, vendor, link)
}
func (u *unit) finishMediaJob(state string, res result) {
	jobState := "review"
	switch state {
	case "paid", "done":
		jobState = "succeeded"
	case "released":
		jobState = "failed"
		if res.cancelled {
			jobState = "cancelled"
		}
	}
	if res.body != nil && state == "review" {
		jobState = "billing_review"
	}
	out := gin.H{"state": state}
	if len(res.assets) > 0 {
		assets := []gin.H{}
		var kind string
		check(u.row("select kind from media_jobs where app=$1 and id=$2", u.app, u.id).Scan(&kind))
		for i, link := range res.assets {
			if !resultURL(link) {
				continue
			}
			id := "asset-" + digestToken(u.app + "/" + u.id + "/" + strconvIndex(i))[:24]
			u.exec("insert into media_assets(app,member,id,kind,url,expires) values($1,$2,$3,$4,$5,now()+interval '24 hours') on conflict do nothing", u.app, u.user, id, kind, link)
			assets = append(assets, gin.H{"asset_id": id, "kind": kind})
		}
		out["assets"] = assets
	}
	if res.known {
		out["usage"] = gin.H{"quantity": res.input, "spec": res.spec, "image_counts": res.imageCounts}
	}
	u.exec("update media_jobs set state=$3,result=$4,credential_cipher='',credential_env='',updated=now() where app=$1 and id=$2", u.app, u.id, jobState, encoded(out))
}
func strconvIndex(i int) string { return fmt.Sprint(i) }
func (r *request) mediaPayload(p Provider) gin.H {
	b := r.body
	if p.Kind == "image" {
		switch p.Protocol {
		case "volc-image":
			payload := gin.H{"model": p.Model, "prompt": b["prompt"], "size": b["size"], "response_format": "url"}
			if format := str(b["output_format"]); format != "" && format != "auto" {
				payload["output_format"] = format
			}
			count := integer(b["count"])
			if count > 1 {
				payload["sequential_image_generation"] = "auto"
				payload["sequential_image_generation_options"] = gin.H{"max_images": count}
			}
			refs := []string{}
			for _, item := range list(b["reference_images"]) {
				refs = append(refs, r.assetURL(assetID(item)))
			}
			if len(refs) == 1 {
				payload["image"] = refs[0]
			} else if len(refs) > 1 {
				payload["image"] = refs
			}
			return payload
		case "ali-image":
			return gin.H{"model": p.Model, "input": gin.H{"prompt": b["prompt"]}, "parameters": gin.H{"size": strings.ReplaceAll(str(b["size"]), "x", "*"), "n": b["count"]}}
		case "openai-image":
			return gin.H{"model": p.Model, "prompt": b["prompt"], "size": b["size"], "n": b["count"], "response_format": "url"}
		}
	}
	if p.Protocol == "volc-video" {
		content := []gin.H{{"type": "text", "text": b["prompt"]}}
		if b["first_frame"] != nil {
			content = append(content, gin.H{"type": "image_url", "image_url": gin.H{"url": r.assetURL(assetID(b["first_frame"]))}, "role": "first_frame"})
		}
		out := gin.H{"model": p.Model, "content": content, "duration": b["duration_seconds"], "resolution": b["resolution"], "ratio": b["aspect_ratio"]}
		if v, ok := b["audio"]; ok {
			out["generate_audio"] = v
		}
		return out
	}
	return gin.H{"model": p.Model, "input": gin.H{"prompt": b["prompt"]}, "parameters": gin.H{"resolution": strings.ToUpper(str(b["resolution"])), "ratio": b["aspect_ratio"], "duration": b["duration_seconds"]}}
}
func (r *request) sendMedia(p Provider) result {
	req, e := http.NewRequest("POST", p.URL, bytes.NewReader(encoded(r.mediaPayload(p))))
	check(e)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.secret)
	if strings.HasPrefix(p.Protocol, "ali-") {
		req.Header.Set("X-DashScope-Async", "enable")
	}
	resp, e := r.client.Do(req)
	if e != nil {
		return result{}
	}
	defer resp.Body.Close()
	out := result{status: resp.StatusCode}
	if out.status < 200 || out.status >= 300 {
		return out
	}
	m, ok := decodeMedia(resp.Body)
	if !ok {
		return out
	}
	if p.Protocol == "volc-video" || strings.HasPrefix(p.Protocol, "ali-") {
		id := str(m["id"])
		if p.Protocol != "volc-video" {
			id = str(obj(m["output"])["task_id"])
		}
		if valid.MatchString(id) {
			out.vendorID = id
			out.pending = true
		}
		return out
	}
	return mediaResult(p, m, r.body, out.status)
}
func decodeMedia(reader io.Reader) (map[string]any, bool) {
	raw, e := io.ReadAll(io.LimitReader(reader, 2<<20+1))
	if e != nil || len(raw) > 2<<20 {
		return nil, false
	}
	var m map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	e = decoder.Decode(&m)
	return m, e == nil
}
func mediaQuantity(m map[string]any, key string) (int64, bool) {
	v, ok := m[key].(json.Number)
	if !ok {
		return 0, false
	}
	n, e := v.Float64()
	if e != nil || n <= 0 || n > 1000000 {
		return 0, false
	}
	return int64(math.Ceil(n)), true
}
func mediaResult(p Provider, m, body map[string]any, status int) result {
	out := result{status: status, spec: specOf(p.Kind, body), providerUsage: providerUsage(m)}
	if p.Kind == "image" {
		out.imageCounts = map[string]int64{}
		items := list(m["data"])
		if p.Protocol == "ali-image" {
			items = list(obj(m["output"])["results"])
		}
		for _, v := range items {
			item := obj(v)
			link := str(item["url"])
			if resultURL(link) {
				out.assets = append(out.assets, link)
				size := str(item["size"])
				if size == "" {
					size = specOf(p.Kind, body)
				}
				size = strings.ReplaceAll(strings.ToLower(size), "*", "x")
				out.imageCounts[size]++
			}
		}
		out.input = int64(len(out.assets))
		out.known = out.input > 0
	} else {
		link := str(obj(m["content"])["video_url"])
		if p.Protocol == "ali-video" {
			link = str(obj(m["output"])["video_url"])
		}
		if resultURL(link) {
			out.assets = []string{link}
		}
		out.input, out.known = mediaQuantity(m, "duration")
		if p.Protocol == "ali-video" {
			out.input, out.known = mediaQuantity(obj(m["usage"]), "duration")
			if !out.known {
				out.input, out.known = mediaQuantity(obj(m["usage"]), "output_video_duration")
			}
		}
		if p.Protocol == "ali-video" {
			if sr, ok := numeric(obj(m["usage"]), "SR"); ok && sr > 0 {
				out.spec = fmt.Sprintf("%dp", sr)
			}
		}
		if resolution := str(m["resolution"]); resolution != "" {
			out.spec = strings.ToLower(resolution)
		}
	}
	if len(out.assets) > 0 {
		out.body = gin.H{"generated": len(out.assets), "quantity": out.input}
	}
	return out
}

type pollJob struct {
	app, id, user, feature, alias, kind, link, cipher, env, supplier string
	provider                                                         Provider
	body                                                             map[string]any
	billing                                                          billing
}

func (s *Server) pollMediaOnce() { s.pollMediaJob("", "") }
func (s *Server) pollMediaJob(app, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	var job pollJob
	var p, b, price []byte
	e := s.pool.QueryRow(ctx, `update media_jobs set next_poll=now()+interval '15 seconds' where (app,id)=(select app,id from media_jobs where state in ('running','cancel_requested') and (($1='' and next_poll<=now()) or (app=$1 and id=$2)) order by next_poll limit 1)
 returning app,id,member,feature,alias,kind,poll_url,credential_cipher,credential_env,supplier,provider_snapshot,body,pricing`, app, id).Scan(&job.app, &job.id, &job.user, &job.feature, &job.alias, &job.kind, &job.link, &job.cipher, &job.env, &job.supplier, &p, &b, &price)
	cancel()
	if e == pgx.ErrNoRows {
		return
	}
	check(e)
	check(json.Unmarshal(p, &job.provider))
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	check(decoder.Decode(&job.body))
	job.billing = decodeBilling(price, 0)
	job.provider.secret = supplierSecret(job.supplier, Supplier{Ciphertext: job.cipher, KeyEnv: job.env})
	if job.provider.secret == "" {
		return
	}
	require(secureURL(job.link), 400, "invalid_poll_url")
	pollCtx, pollCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer pollCancel()
	req, e := http.NewRequestWithContext(pollCtx, "GET", job.link, nil)
	check(e)
	req.Header.Set("Authorization", "Bearer "+job.provider.secret)
	resp, e := s.client.Do(req)
	if e != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return
	}
	m, ok := decodeMedia(resp.Body)
	if !ok {
		return
	}
	_, e = s.pool.Exec(pollCtx, "update media_jobs set native_result=$3 where app=$1 and id=$2 and native and state in ('running','cancel_requested')", job.app, job.id, encoded(m))
	check(e)
	status := strings.ToLower(str(m["status"]))
	if strings.HasPrefix(job.provider.Protocol, "ali-") {
		status = strings.ToLower(str(obj(m["output"])["task_status"]))
	}
	if !has([]string{"succeeded", "failed", "canceled", "cancelled", "expired", "unknown"}, status) {
		return
	}
	r := &request{Server: s, configuration: s.state.Load(), app: job.app, user: job.user, id: job.id, feature: job.feature, body: job.body}
	r.atomic(func(u *unit) {
		var current string
		check(u.row("select state from media_jobs where app=$1 and id=$2 for update", r.app, r.id).Scan(&current))
		if !has([]string{"running", "cancel_requested"}, current) {
			return
		}
		var attempt int
		check(u.row("select max(n) from attempts where app=$1 and id=$2", r.app, r.id).Scan(&attempt))
		res := result{status: 200, providerUsage: providerUsage(m)}
		if status == "succeeded" {
			res = mediaResult(job.provider, m, job.body, 200)
		}
		// Failed provider tasks may have incurred cost. Only confirmed usage is
		// recorded; the upstream estimate stays reserved until reconciled.
		if status == "failed" || status == "cancelled" || status == "canceled" {
			res.cancelled = status == "cancelled" || status == "canceled"
			r.recordAttempt(u, job.provider, attempt, res, false)
			u.mark(r.id, "released", 0)
			u.finishMediaJob("released", res)
			return
		}
		r.recordAttempt(u, job.provider, attempt, res, false)
		state := r.settleResult(u, job.billing, job.kind, res, false)
		u.finishMediaJob(state, res)
	})
	var stored []byte
	_ = s.pool.QueryRow(pollCtx, "select result from media_jobs where app=$1 and id=$2", job.app, job.id).Scan(&stored)
	r.captureLog(job.alias, gin.H{"status": status, "model": job.alias, "task_id": job.id, "result": json.RawMessage(stored)}, true)
}
func (s *Server) mediaWorker() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for now := range ticker.C {
		if now.Unix()%60 < 2 {
			s.expireMedia()
		}
		func() {
			defer func() {
				if recover() != nil {
					log.Print("media poll requires reconciliation")
				}
			}()
			s.pollMediaOnce()
		}()
	}
}
func (r *request) cancelMedia() any {
	id := r.c.Param("id")
	validID(id)
	var state, feature, alias, protocol, link, cipher, env, supplier string
	claimed := false
	r.atomic(func(u *unit) {
		e := u.row("select state,feature,alias,protocol,poll_url,credential_cipher,credential_env,supplier from media_jobs where app=$1 and member=$2 and id=$3 for update", r.app, r.user, id).Scan(&state, &feature, &alias, &protocol, &link, &cipher, &env, &supplier)
		require(e == nil, 404, "task_not_found")
		require((len(r.caller.features) == 0 || has(r.caller.features, feature)) && (len(r.caller.aliases) == 0 || has(r.caller.aliases, alias)), 403, "task_denied")
		if state == "running" {
			require(protocol == "volc-video" || has([]string{"ali-image", "ali-video"}, protocol), 409, "cancel_unsupported")
			u.exec("update media_jobs set state='cancel_requested',next_poll=now()+interval '15 seconds' where app=$1 and id=$2", r.app, id)
			u.adminAudit("task.cancel", id)
			claimed = true
			state = "cancel_requested"
		} else if state == "submitting" {
			panic(problem{409, "submission_unknown"})
		}
	})
	if !claimed {
		return gin.H{"task_id": id, "state": state}
	}
	secret := supplierSecret(supplier, Supplier{Ciphertext: cipher, KeyEnv: env})
	require(secret != "" && secureURL(link), 409, "credential_unavailable")
	request := func(method, url string) (*http.Response, error) {
		req, e := http.NewRequestWithContext(r.c.Request.Context(), method, url, nil)
		if e != nil {
			return nil, e
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		return r.client.Do(req)
	}
	restore := func() {
		r.atomic(func(u *unit) {
			u.exec("update media_jobs set state='running',next_poll=now() where app=$1 and id=$2 and state='cancel_requested'", r.app, id)
		})
	}
	method, endpoint := "POST", link+"/cancel"
	if protocol == "volc-video" {
		// This vendor also uses DELETE to delete completed records. Query first;
		// never send DELETE for a task already reported running or terminal.
		response, e := request("GET", link)
		if e != nil {
			return gin.H{"task_id": id, "state": state}
		}
		m, ok := decodeMedia(response.Body)
		response.Body.Close()
		if !ok || str(m["status"]) != "queued" {
			restore()
			panic(problem{409, "upstream_not_queued"})
		}
		method, endpoint = "DELETE", link
	}
	response, e := request(method, endpoint)
	if e != nil {
		return gin.H{"task_id": id, "state": state}
	}
	response.Body.Close()
	if response.StatusCode >= 400 && response.StatusCode < 500 {
		restore()
		panic(problem{409, "upstream_cancel_rejected"})
	}
	// Only confirmed terminal polling releases member funds.
	return gin.H{"task_id": id, "state": state}
}
func (r *request) sendVendorSpeech(p Provider) result {
	format := str(r.body["response_format"])
	if format == "auto" {
		if p.Protocol == "ali-speech" {
			format = "wav"
		} else {
			format = "mp3"
		}
	}
	input := str(r.body["input"])
	voice := p.Voices[str(r.body["voice"])]
	payload := gin.H{"model": p.Model, "input": gin.H{"text": input, "voice": voice}}
	if p.Protocol == "volc-speech" {
		payload = gin.H{"user": gin.H{"uid": digestToken(r.app + "/" + r.user)[:24]}, "req_params": gin.H{"text": input, "speaker": voice, "audio_params": gin.H{"format": format, "sample_rate": 24000}}}
	}
	req, e := http.NewRequest("POST", p.URL, bytes.NewReader(encoded(payload)))
	check(e)
	req.Header.Set("Content-Type", "application/json")
	if p.Protocol == "volc-speech" {
		req.Header.Set("X-Api-Key", p.secret)
		req.Header.Set("X-Api-Resource-Id", p.ResourceID)
		req.Header.Set("X-Api-Request-Id", digestToken(r.app + "/" + r.id)[:32])
	} else {
		req.Header.Set("Authorization", "Bearer "+p.secret)
	}
	resp, e := r.client.Do(req)
	if e != nil {
		return result{}
	}
	defer resp.Body.Close()
	out := result{status: resp.StatusCode, spec: format}
	if out.status != 200 {
		return out
	}
	if p.Protocol == "ali-speech" {
		m, ok := decodeMedia(resp.Body)
		if !ok {
			return out
		}
		audio := obj(obj(m["output"])["audio"])
		link := str(audio["url"])
		if resultURL(link) {
			out.assets = []string{link}
		} else if data, e := base64.StdEncoding.DecodeString(str(audio["data"])); e == nil && len(data) > 0 && len(data) <= 4<<20 {
			if saveFile(r.file(r.id, "result"), data) != nil {
				return out
			}
		} else {
			return out
		}
		out.providerUsage = providerUsage(m)
		out.input, out.known = mediaQuantity(obj(m["usage"]), "characters")
		out.body = gin.H{"task_id": r.id}
		return out
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 12<<20))
	decoder.UseNumber()
	var buf bytes.Buffer
	var complete bool
	for {
		var chunk map[string]any
		if decoder.Decode(&chunk) != nil {
			break
		}
		code, _ := numeric(chunk, "code")
		if code == 20000000 {
			complete = true
			break
		}
		if code != 0 {
			return out
		}
		raw := str(chunk["data"])
		if raw == "" {
			continue
		}
		data, e := base64.StdEncoding.DecodeString(raw)
		if e != nil || buf.Len()+len(data) > 4<<20 {
			return out
		}
		buf.Write(data)
	}
	if !complete || buf.Len() == 0 || saveFile(r.file(r.id, "result"), buf.Bytes()) != nil {
		return out
	}
	out.body = gin.H{"task_id": r.id}
	out.input = int64(len([]rune(input)))
	out.known = true
	return out
}

func (s *Server) expireMedia() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, e := s.pool.Exec(ctx, `with expired as(update media_jobs set state='review',updated=now() where (app,id) in (select app,id from media_jobs where state in ('running','cancel_requested') and created<now()-interval '24 hours' limit 20) returning app,id)
 update operations o set state='review' from expired x where o.app=x.app and o.id=x.id and o.state='sent'`)
	if e != nil {
		log.Print("expired task review failed")
	}

	_, err := s.pool.Exec(ctx, `delete from media_assets where (app,member,id) in (select app,member,id from media_assets where expires<=now() limit 200)`)
	if err != nil {
		log.Print("media asset cleanup failed")
	}
	_, err = s.pool.Exec(ctx, `update media_jobs set native_result=null where (app,id) in (select app,id from media_jobs where native_result is not null and created<now()-interval '24 hours' limit 200)`)
	if err != nil {
		log.Print("media result cleanup failed")
	}
}

func providerUsage(m map[string]any) map[string]int64 {
	out := map[string]int64{}
	usage := obj(m["usage"])
	for _, key := range []string{"input_tokens", "output_tokens", "prompt_tokens", "completion_tokens", "total_tokens", "image_count", "generated_images", "characters", "duration", "output_video_duration", "SR"} {
		if n, ok := numeric(usage, key); ok {
			out[key] = n
		} else if n, ok := mediaQuantity(usage, key); ok {
			out[key] = n
		}
	}
	if n, ok := mediaQuantity(m, "duration"); ok {
		out["duration"] = n
	}
	return out
}

package main

import (
	"context"
	"net/http"
	"testing"
)

// The same member and the same request IDs in other applications must not
// change any count or price. The first text request includes a rejected retry.
func TestMemberUsageReport(t *testing.T) {
	providers := map[string]Provider{}
	for _, id := range []string{"a", "b"} {
		providers[id] = Provider{Supplier: "mock", Model: id, Kind: "chat", Lane: "paid", Cap: 1000, Path: "/chat", Input: 500, Output: 1000}
	}
	x := newAccessFixture(t, providers, map[string]Supplier{"mock": {Name: "Mock", BaseURL: "https://mock.example.com"}}, http.DefaultClient)
	ctx := context.Background()
	_, err := x.s.pool.Exec(ctx, `
 insert into requests(app,id,member,feature,alias,modality,digest,state,config_revision)
 values ('test','r1','U1','ask','assistant','chat','x','succeeded',1),
 ('test','r2','U1','draw','poster','image','x','succeeded',1),
 ('test','r3','U1','film','clip','video','x','failed',1),
 ('test','r4','U1','voice','speak','speech','x','succeeded',1),
 ('test','r5','U1','voice','listen','transcriptions','x','succeeded',1),
 ('test','r6','U2','ask','assistant','chat','x','succeeded',1),
 ('other','r1','U1','ask','assistant','chat','x','succeeded',1);
 insert into attempts(app,id,n,provider,model,supplier,protocol,lane,status,input_units,output_units,cached_units,cache_write,reserved,cost,cost_unit,input_rate,output_rate,created)
 select app,id,n,'mock',model,'vendor','mock','paid',status,i,o,c,w,1000,price,'units',500,1000,'2025-01-31 23:59:59+00'
 from (values
 ('test','r1',1,'a',429,null,null,null,null,0),
 ('test','r1',2,'b',200,1000,100,800,20,280),
 ('test','r2',1,'image',200,2,0,0,0,30),
 ('test','r3',1,'video',500,5,0,0,0,200),
 ('test','r4',1,'audio',200,50,0,0,0,15),
 ('test','r5',1,'stt',200,null,null,null,null,null),
 ('test','r6',1,'a',200,7,2,0,0,11),
 ('other','r1',1,'a',200,9000,400,0,0,9999)
 ) as v(app,id,n,model,status,i,o,c,w,price)`)
	check(err)
	verifyProjection := func() {
		t.Helper()
		var mismatch int
		check(x.s.pool.QueryRow(ctx, `with actual as (
            select a.app,(a.created at time zone 'UTC')::date as day,d.dimension,d.subject,
                sum(coalesce(a.confirmed_cost,a.cost,a.reserved)) amount
            from attempts a join requests r using(app,id)
            cross join lateral (values ('app',''),('member',r.member),('feature',r.feature),('key',r.access_key_id)) d(dimension,subject)
            group by 1,2,3,4
        ) select count(*) from actual a full join daily_budget b using(app,day,dimension,subject)
        where coalesce(a.amount,0)<>coalesce(b.amount,0)`).Scan(&mismatch))
		if mismatch != 0 {
			t.Fatal("daily budget differs from raw attempts", mismatch)
		}
	}
	verifyProjection()
	defer verifyProjection()
	const path = "/admin/apps/test/records/usage?"
	get := func(q string) []any { t.Helper(); return list(x.do("GET", path+q, "", "", "", nil, 200)["items"]) }
	one := func(q string) map[string]any {
		t.Helper()
		rows := get(q)
		if len(rows) != 1 {
			t.Fatalf("expected one row for %s, got %v", q, rows)
		}
		return obj(rows[0])
	}
	verify := func(row map[string]any, want map[string]int) {
		t.Helper()
		for k, v := range want {
			if row[k] != float64(v) {
				t.Fatalf("%s expected %d in %v", k, v, row)
			}
		}
	}
	const query = "member=U1&from=2025-01-31&to=2025-01-31"
	row := one(query)
	if row["dimension"] != "U1" {
		t.Fatal(row)
	}
	verify(row, map[string]int{"requests": 5, "attempts": 6, "failures": 2, "failed_requests": 1, "input": 1000, "output": 100, "cached": 800, "written": 20, "images": 2, "video_seconds": 5, "speech_characters": 50, "audio_seconds": 0, "unknown": 1, "cost": 525, "estimated_cost": 525, "confirmed_cost": 0, "reserved": 1000, "unknown_cost": 1})
	verify(one(query+"&by=total&feature=ask"), map[string]int{"requests": 1, "attempts": 2, "cost": 280})
	verify(one(query+"&by=request&model=b"), map[string]int{"requests": 1, "attempts": 1, "cost": 280})
	verify(one("period=all&member=U2&by=model"), map[string]int{"requests": 1, "input": 7, "cost": 11})
	if len(get("period=all&offset=1")) != 1 {
		t.Fatal("member pagination")
	}
	if len(get("period=all")) != 2 || len(get("from=2025-02-01&to=2025-02-01")) != 0 {
		t.Fatal("member or date isolation")
	}
	x.do("GET", path+"from=2025-02-01&to=2025-01-31", "", "", "", nil, 400)
	x.do("GET", path+"by=bogus", "", "", "", nil, 400)
	x.do("GET", path+"period=year", "", "", "", nil, 400)
	x.do("GET", path+"from=2025-01-31", "", "", "", nil, 400)
	x.do("POST", "/admin/apps/test/attempts/r1/cost", "", "", "", map[string]any{"Attempt": 3, "Cost": 1, "Evidence": "wrong attempt"}, 409)

	x.do("POST", "/admin/apps/test/attempts/r1/cost", "", "", "", map[string]any{"Attempt": 2, "Cost": 260, "Evidence": "test"}, 200)
	verify(one(query), map[string]int{"cost": 505, "estimated_cost": 245, "confirmed_cost": 260, "reserved": 1000})
	x.do("POST", "/admin/apps/test/attempts/r5/cost", "", "", "", map[string]any{"Attempt": 1, "Cost": 0, "Evidence": "no charge"}, 200)
	verify(one(query), map[string]int{"cost": 505, "unknown": 1, "reserved": 0, "unknown_cost": 0})
	x.do("POST", "/admin/apps/test/reconcile/r5", "", "", "", map[string]any{"Known": true, "Input": 12, "Evidence": "duration"}, 200)
	verify(one(query), map[string]int{"cost": 505, "audio_seconds": 12, "unknown": 0, "confirmed_cost": 260})
}

func TestCostSources(t *testing.T) {
	read, write := int64(100), int64(800)
	text := Provider{Kind: "chat", Input: 500, Output: 1000, CacheRead: &read, CacheWrite: &write}
	for _, tc := range []struct {
		name     string
		provider Provider
		usage    result
		want     any
	}{
		{"cache", text, result{known: true, input: 1000, cached: 800, written: 20, output: 100}, int64(286)},
		{"unknown text", text, result{}, nil},
		{"unallocated subscription", Provider{Lane: "pass", Kind: "chat"}, result{known: true, input: 25}, nil},
		{"image quantity", Provider{Kind: "image", Input: 30000000}, result{known: true, input: 2}, int64(60000)},
		{"media tokens", Provider{Kind: "video", CostUnit: "tokens", Input: 100, Output: 200}, result{known: true, input: 5, providerUsage: map[string]int64{"input_tokens": 1000, "output_tokens": 50}}, int64(110)},
		{"unreported tokens", Provider{Kind: "video", CostUnit: "tokens", Input: 100, Output: 200}, result{known: true, input: 5}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := estimateCost(tc.provider, tc.usage, false); got != tc.want {
				t.Errorf("cost %v, want %v", got, tc.want)
			}
		})
	}
}

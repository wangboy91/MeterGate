package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"github.com/gin-gonic/gin"
	"os"
	"strings"
)

var mountUI = func(*gin.Engine) {}

func (s *Server) audit(g *gin.Engine) {
	mountUI(g)
	secret := os.Getenv("MG_AUDIT")
	if len(secret) < 32 {
		return
	}
	hash := sha256.Sum256([]byte(secret))
	_, exists := s.state.Load().keys[hash]
	require(!exists, 500, "duplicate_key")
	g.GET("/internal/attempts", func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(token))
		if !ok || subtle.ConstantTimeCompare(hash[:], got[:]) != 1 || !valid.MatchString(c.Query("app")) {
			c.Status(403)
			return
		}
		rows, e := s.pool.Query(c.Request.Context(), `select id,member,feature,state,provider,model,lane,status,coalesce(input_units::text,'?')||' / '||coalesce(output_units::text,'?'),coalesce(confirmed_cost::text,cost::text,'?')
 from attempts join requests using(app,id) where app=$1 and ($2='' or id=$2 or member=$2) order by attempts.created desc,n desc limit 100`, c.Query("app"), c.Query("id"))
		if e != nil {
			c.Status(503)
			return
		}
		defer rows.Close()
		out := []gin.H{}
		for rows.Next() {
			v, e := rows.Values()
			if e != nil {
				c.Status(503)
				return
			}
			row := gin.H{}
			for i, key := range []string{"id", "member", "feature", "state", "provider", "model", "lane", "status", "units", "cost"} {
				row[key] = v[i]
			}
			out = append(out, row)
		}
		if rows.Err() != nil {
			c.Status(503)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, out)
	})
}

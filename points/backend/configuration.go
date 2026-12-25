package main

import (
	"strings"
)

func (u *unit) configure(action string, v command) M {
	id(v.ID)
	if action == "revoke" {
		u.exec("update api_keys set revoked=true where app=$1 and id=$2", u.app, v.ID)
		return M{"revoked": true}
	}
	name(v.Name)
	switch action {
	case "keys":
		must(v.Scope == "all" || v.Scope == "read" || v.Scope == "fund" || v.Scope == "spend", 400, "请选择权限")
		secret := "pd_" + token()
		u.exec("insert into api_keys(app,id,name,digest,scope) values($1,$2,$3,$4,$5)", u.app, v.ID, v.Name, digest(secret), v.Scope)
		return M{"id": v.ID, "token": secret}
	case "currencies":
		parts := strings.Split(v.Priority, ",")
		allowed := map[string]bool{"purchase": true, "gift": true, "membership": true}
		must(len(parts) == 3 && v.Credit >= 0 && v.Credit <= limit, 400, "优先级或授信无效")
		for _, source := range parts {
			must(allowed[source], 400, "请为三种来源分别设置优先级")
			delete(allowed, source)
		}
		u.exec(`insert into currencies(app,code,name,priority,credit_limit,disabled) values($1,$2,$3,$4,$5,$6)
   on conflict(app,code) do update set name=excluded.name,priority=excluded.priority,credit_limit=excluded.credit_limit,disabled=excluded.disabled`, u.app, v.ID, v.Name, v.Priority, v.Credit, v.Disabled)
	case "plans":
		validMode(v.Mode)
		must(v.Fixed >= 0 && v.Fixed <= limit && (v.Fixed > 0) != (len(v.Rates) > 0) && len(v.Rates) <= 60, 400, "固定价和按项目计价请选择一种")
		for code, rate := range v.Rates {
			id(code)
			positive(rate)
		}
		seen := map[string]bool{}
		for _, metric := range v.Required {
			must(v.Rates[metric] > 0 && !seen[metric], 400, "必填项须为已定价且不重复的项目")
			seen[metric] = true
		}
		if v.Required == nil {
			v.Required = []string{}
		}
		if v.Rates == nil {
			v.Rates = map[string]int64{}
		}
		must(u.number("select count(*) from currencies where app=$1 and code=$2 and not disabled", u.app, id(v.Currency)) == 1, 400, "积分类型不存在或已停用")
		version := u.number("select coalesce(max(version),0)+1 from plans where app=$1 and code=$2", u.app, v.ID)
		u.exec("insert into plans(app,code,version,currency,name,mode,fixed,rates,required) values($1,$2,$3,$4,$5,$6,$7,$8,$9)", u.app, v.ID, version, v.Currency, v.Name, v.Mode, v.Fixed, encode(v.Rates), v.Required)
		return M{"id": v.ID, "version": version}
	}
	return M{"id": v.ID}
}

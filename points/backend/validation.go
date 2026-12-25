package main

import (
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fault struct {
	status int
	msg    string
}

func must(ok bool, status int, msg string) {
	if !ok {
		panic(fault{status, msg})
	}
}
func check(err error) {
	if err == nil {
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		panic(fault{404, "记录不存在"})
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		panic(fault{409, "编号已存在，请检查原记录"})
	}
	panic(err)
}

var validID = regexp.MustCompile("^[A-Za-z0-9_.:@-]{1,128}$")

func id(s string) string {
	must(s != "." && s != ".." && validID.MatchString(s), 400, "编号限 1 至 128 个英文字符、数字或 _ . : @ -")
	return s
}
func name(s string) string {
	s = strings.TrimSpace(s)
	must(s != "" && len(s) <= 160, 400, "请填写名称")
	return s
}

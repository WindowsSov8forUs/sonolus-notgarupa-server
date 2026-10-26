package main

import (
	"flag"
	"reflect"
	"testing"
	"time"
)

func TestApplyEnv(t *testing.T) {
	fs := flag.NewFlagSet("devserver", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "")
	cache := fs.String("official-cache", ".cache/official", "")
	ttl := fs.Duration("test-cache-ttl", 24*time.Hour, "")
	var packs packList
	fs.Var(&packs, "pack", "")
	t.Setenv("NOTGARUPA_ADDR", ":9000")
	t.Setenv("NOTGARUPA_OFFICIAL_CACHE", "/data/cache/official")
	t.Setenv("NOTGARUPA_TEST_CACHE_TTL", "6h")
	t.Setenv("NOTGARUPA_PACK", "/data/packs/skin, /data/packs/effect,")
	if err := fs.Parse([]string{"-addr", ":7000"}); err != nil {
		t.Fatal(err)
	}
	if err := applyEnv(fs); err != nil {
		t.Fatal(err)
	}
	if *addr != ":7000" {
		t.Errorf("addr %q: the command line must win over the environment", *addr)
	}
	if *cache != "/data/cache/official" || *ttl != 6*time.Hour {
		t.Errorf("official-cache %q, test-cache-ttl %v", *cache, *ttl)
	}
	if want := (packList{"/data/packs/skin", "/data/packs/effect"}); !reflect.DeepEqual(packs, want) {
		t.Errorf("pack %q, want %q", packs, want)
	}

	t.Setenv("NOTGARUPA_TEST_CACHE_TTL", "soon")
	if err := applyEnv(fs); err == nil {
		t.Error("an invalid duration must fail")
	}
}

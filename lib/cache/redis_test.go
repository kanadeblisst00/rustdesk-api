package cache

import (
	"fmt"
	"reflect"
	"testing"
)

func TestRedisSet(t *testing.T) {
	//rc := New("redis")
	rc, key := testRedis(t)
	err := rc.Set(key, "ddd", 0)
	if err != nil {
		fmt.Println(err.Error())
		t.Fatalf("写入失败")
	}
}

func TestRedisGet(t *testing.T) {
	rc, key := testRedis(t)
	err := rc.Set(key, "451156", 300)
	if err != nil {
		t.Fatalf("写入失败")
	}
	res := ""
	err = rc.Get(key, &res)
	if err != nil {
		t.Fatalf("读取失败")
	}
	fmt.Println("res", res)
}

func TestRedisGetJson(t *testing.T) {
	rc, key := testRedis(t)
	type r struct {
		Aa string `json:"a"`
		B  string `json:"c"`
	}
	old := &r{
		Aa: "ab", B: "cdc",
	}
	err := rc.Set(key, old, 300)
	if err != nil {
		t.Fatalf("写入失败")
	}

	res := &r{}
	err2 := rc.Get(key, res)
	if err2 != nil {
		t.Fatalf("读取失败")
	}
	if !reflect.DeepEqual(res, old) {
		t.Fatalf("读取错误")
	}
	fmt.Println(res, res.Aa)
}

func BenchmarkRSet(b *testing.B) {
	rc, key := testRedis(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rc.Set(key, "{dsv}", 1000)
	}
}

func BenchmarkRGet(b *testing.B) {
	rc, key := testRedis(b)
	b.ResetTimer()
	v := ""
	for i := 0; i < b.N; i++ {
		rc.Get(key, &v)
	}
}

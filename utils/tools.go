package utils

import (
	"crypto/md5"
	crand "crypto/rand"
	"fmt"
	"strings"
)

func Md5(str string) string {
	t := md5.Sum(([]byte)(str))
	return fmt.Sprintf("%x", t)
}

// RandomString 生成随机字符串
func RandomString(n int) string {
	const letterBytes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	length := len(letterBytes)
	b := make([]byte, n)
	randomBytes := make([]byte, n)
	if _, err := crand.Read(randomBytes); err != nil {
		return ""
	}
	for i, rb := range randomBytes {
		b[i] = letterBytes[int(rb)%length]
	}
	return string(b)
}

// Keys 泛型函数，K 是键类型，V 是值类型
func Keys[K comparable, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// Values 泛型函数，K 是键类型，V 是值类型
func Values[K comparable, V any](m map[K]V) []V {
	values := make([]V, 0, len(m))
	for _, v := range m {
		values = append(values, v)
	}
	return values
}

func InArray(k string, arr []string) bool {
	for _, v := range arr {
		if k == v {
			return true
		}
	}
	return false
}

func StringConcat(strs ...string) string {
	var builder strings.Builder
	for _, str := range strs {
		builder.WriteString(str)
	}
	return builder.String()
}

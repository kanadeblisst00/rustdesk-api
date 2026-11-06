package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestBodyLimit(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		router := gin.New()
		router.Use(BodyLimit(8))
		router.POST("/", func(c *gin.Context) {
			b, err := io.ReadAll(c.Request.Body)
			if err != nil {
				c.Status(http.StatusRequestEntityTooLarge)
				return
			}
			c.Data(200, "text/plain", b)
		})
		for _, size := range []int{8, 9} {
			r := httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", size)))
			if unknown {
				r.ContentLength = -1
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			want := 200
			if size > 8 {
				want = 413
			}
			if w.Code != want {
				t.Fatalf("unknown=%v size=%d status=%d", unknown, size, w.Code)
			}
		}
	}
}

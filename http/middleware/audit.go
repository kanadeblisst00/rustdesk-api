package middleware

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
)

const maxAuditBody = 256 * 1024

func AuditIngest(allowedSources string) gin.HandlerFunc {
	var sources []netip.Prefix
	if allowedSources = strings.TrimSpace(allowedSources); allowedSources != "" {
		for _, source := range strings.Split(allowedSources, ",") {
			source = strings.TrimSpace(source)
			if ip, err := netip.ParseAddr(source); err == nil && ip.Zone() == "" {
				ip = ip.Unmap()
				sources = append(sources, netip.PrefixFrom(ip, ip.BitLen()))
				continue
			}
			prefix, err := netip.ParsePrefix(source)
			if err != nil {
				panic(fmt.Errorf("invalid app.audit-allowed-sources entry %q: %w", source, err))
			}
			sources = append(sources, prefix)
		}
	}

	return func(c *gin.Context) {
		if len(sources) > 0 {
			ip, _ := netip.ParseAddr(c.ClientIP())
			allowed := false
			for _, source := range sources {
				if source.Contains(ip) || source.Contains(ip.Unmap()) {
					allowed = true
					break
				}
			}
			if !allowed {
				c.AbortWithStatusJSON(http.StatusForbidden, response.ErrorResponse{Error: "Audit source not allowed"})
				return
			}
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAuditBody)
		c.Next()
	}
}

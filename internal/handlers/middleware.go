package handlers

import (
	"crypto/subtle"
	"net/http"

	"github.com/gin-gonic/gin"
)

// AuthMiddleware rejects any request not carrying the configured bearer token.
func AuthMiddleware(token string) gin.HandlerFunc {
	expected := []byte("Bearer " + token)

	return func(c *gin.Context) {
		provided := []byte(c.GetHeader("Authorization"))
		// Constant-time so a caller cannot recover the token byte by byte from response timing.
		if subtle.ConstantTimeCompare(provided, expected) != 1 {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	}
}

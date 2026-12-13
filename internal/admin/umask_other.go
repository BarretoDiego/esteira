//go:build !unix

package admin

// umask é um no-op fora de sistemas Unix (Windows não tem umask).
func umask(m int) int { return m }

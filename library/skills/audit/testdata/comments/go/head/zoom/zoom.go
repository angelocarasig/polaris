//go:build darwin

package zoom

// Old says what it did before this change.
func Old() int { return 1 }

var help = "https://example.com/zoom"

var raw = `C:\\path // inside a raw string`

// Scale doubles x.
func Scale(x int) int { return x * 2 /* fast path */ }

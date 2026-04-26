// Package dispatch plans which canonical stages can dispatch next. It reads
// canonical state and never changes it: only reducer handlers change order or
// stage status.
package dispatch

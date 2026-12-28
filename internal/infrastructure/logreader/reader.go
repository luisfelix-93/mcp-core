package logreader

import "context"

type LogReader interface {
	Read(ctx context.Context, path string, opts ReadOptions) (*LogContent, error)
}

type ReadOptions struct {
	MaxLines    int
	TailMode    bool
	FilterLevel string
}

type LogContent struct {
	Lines         []string
	TotalLines    int
	FileSizeBytes int64
	ReadLines     int
}

package main

import (
	"fmt"
	"io"
	"time"

	"github.com/urfave/cli/v2"
	"github.com/vbauerster/mpb/decor"

	"simple-msd/core"
)

const (
	defaultChunks    = 5
	defaultChunkSize = 20 * 1024 * 1024
)

func newApp(stdout, stderr io.Writer) *cli.App {
	return &cli.App{
		Name:      "simple-msd",
		Usage:     "Download a file from one or more HTTP mirrors",
		UsageText: "simple-msd --url URL [--url MIRROR] [options]",
		Writer:    stdout,
		ErrWriter: stderr,
		Flags: []cli.Flag{
			&cli.StringSliceFlag{
				Name:     "url",
				Aliases:  []string{"u"},
				Usage:    "Source `URL` (repeat for mirrors of the same file)",
				Required: true,
			},
			&cli.Int64Flag{
				Name:    "split",
				Aliases: []string{"s"},
				Usage:   "Use at most `N` concurrent chunks",
				Value:   defaultChunks,
			},
			&cli.Int64Flag{
				Name:        "min-split-size",
				Aliases:     []string{"k"},
				Usage:       "Minimum chunk size in `BYTES` when splitting",
				Value:       defaultChunkSize,
				DefaultText: "20 MiB",
			},
			&cli.BoolFlag{
				Name:    "single-bar",
				Aliases: []string{"b"},
				Usage:   "Show one total progress bar instead of one per chunk",
			},
		},
		Action: download,
	}
}

func download(ctx *cli.Context) error {
	stderr := ctx.App.ErrWriter
	chunks := ctx.Int64("split")
	if chunks <= 0 {
		fmt.Fprintf(stderr, "Warning: --split must be positive; using %d.\n", defaultChunks)
		chunks = defaultChunks
	}
	chunkSize := ctx.Int64("min-split-size")
	if chunkSize <= 0 {
		fmt.Fprintf(stderr, "Warning: --min-split-size must be positive; using %d bytes.\n", defaultChunkSize)
		chunkSize = defaultChunkSize
	}

	file, err := core.NewFileDetails(ctx.Context, ctx.StringSlice("url"))
	if err != nil {
		return err
	}

	size := fmt.Sprintf("%d B", file.Size)
	if file.Size >= 1024 {
		size = fmt.Sprintf("%.1f", decor.CounterKiB(file.Size))
	}
	fmt.Fprintf(stderr, "Downloading %q (%s)\n", file.Name, size)
	started := time.Now()
	d := core.Downloader{File: file, ChunkSize: chunkSize, NumberOfChunks: chunks}
	var report func(core.Progress)
	ui := newProgress(stderr, file.Size, ctx.Bool("single-bar"))
	if ui != nil {
		report = ui.update
	}
	err = d.Download(ctx.Context, file.Name, report)
	if ui != nil {
		ui.finish(err != nil)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "Saved %q in %s.\n", file.Name, time.Since(started).Round(time.Millisecond))
	return nil
}

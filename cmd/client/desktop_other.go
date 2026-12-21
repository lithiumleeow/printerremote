//go:build !windows

package main

import (
	"context"
	"fmt"
	"log"
)

func startupError(err error) { log.Print(err) }

func runDesktop(ctx context.Context, url string) {
	fmt.Printf("印桥 PrintBridge 1.2  |  %s\n保持程序运行以接收远程打印任务，按 Ctrl+C 退出。\n", url)
	<-ctx.Done()
}

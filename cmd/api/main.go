package main

import (
	"log/slog"
	"os"
	"renderpdf/internal/service"
)

func main() {
	if err := service.Run(false); err != nil {
		slog.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

package main

import (
	"os"

	"ts-pred-holt-winter/internal/cli"
)

func main() {
	workDir, err := os.Getwd()
	if err != nil {
		workDir = "."
	}
	os.Exit(cli.Run(os.Args[1:], workDir, os.Stdin, os.Stdout, os.Stderr))
}

//go:build !windows

package main

import "fmt"

func isWindowsService() bool { return false }
func runAsService()          {}

func installService() error  { return fmt.Errorf("comando disponível apenas no Windows") }
func removeService() error   { return fmt.Errorf("comando disponível apenas no Windows") }
func startServiceCmd() error { return fmt.Errorf("comando disponível apenas no Windows") }
func stopServiceCmd() error  { return fmt.Errorf("comando disponível apenas no Windows") }

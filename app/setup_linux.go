//go:build linux

package main

import "errors"

// На Linux LANCamp ставит пакет (.deb или Arch), своего установщика нет.
const appTitle, setupTitle = "LANCamp", "LANCamp Setup"

func setupMode() bool                     { return false }
func runSetup()                           {}
func exePath(dir string) string           { return dir + "/lancamp" }
func register(string) error               { return nil }
func startInstalled(string) error         { return errors.New("not used on Linux") }
func checkPlace(string) place             { return place{Error: "not used on Linux"} }
func chooseFolder(string) (string, error) { return "", errors.New("not used on Linux") }

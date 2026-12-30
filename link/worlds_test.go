package main

import "testing"

func TestWorldLines(t *testing.T) {
	got := worldLines("# comment\r\nСтарый мир | node1.dev.khandev.xyz | alex, Steve\r\n\nNew | node1.dev.khandev.xyz:25566\nEvil | evil.com\nEvil | node1.dev.khandev.xyz.evil.com\nbroken\n")
	if len(got) != 2 || got[0].Name != "Старый мир" || got[0].players != "alex, Steve" || got[1].Server != "node1.dev.khandev.xyz:25566" || got[1].players != "" {
		t.Errorf("%+v", got)
	}
}

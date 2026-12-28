package main

import (
	"os"
	"os/exec"
)

const (
	shutterWav = "/usr/share/camera_app/audio/shutter.wav"
	clickWav   = "/usr/share/camera_app/audio/click.wav"
)

func playWavAsync(path string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	go func() {
		cmd := exec.Command("aplay", "-q", path)
		_ = cmd.Run()
	}()
}

func playShutterSound() {
	playWavAsync(shutterWav)
}

func playBeepSound() {
	playWavAsync(clickWav)
}

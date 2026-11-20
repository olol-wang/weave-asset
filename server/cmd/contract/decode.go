package main

import (
	"bytes"
	"image/gif"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/webp"
)

// decodableJPEG 判断 JPEG 能否被真实解码器打开。
func decodableJPEG(data []byte) bool {
	_, err := jpeg.Decode(bytes.NewReader(data))
	return err == nil
}

// decodablePNG 判断 PNG 能否被真实解码器打开。
func decodablePNG(data []byte) bool {
	_, err := png.Decode(bytes.NewReader(data))
	return err == nil
}

// decodableGIF 判断 GIF 能否被真实解码器打开。
func decodableGIF(data []byte) bool {
	_, err := gif.Decode(bytes.NewReader(data))
	return err == nil
}

// decodableWebP 判断 WebP 能否被真实解码器打开。
func decodableWebP(data []byte) bool {
	_, err := webp.Decode(bytes.NewReader(data))
	return err == nil
}

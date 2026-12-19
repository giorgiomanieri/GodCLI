package transcript

import "strings"

// maxImageBytes is MaxImageBytes; tests lower it.
var maxImageBytes = MaxImageBytes

// inlineImage is a base64 image, or its placeholder when it decodes to more than maxImageBytes.
func inlineImage(mediaType, b64 string) Image {
	if mediaType == "" {
		mediaType = "image/png"
	}
	if n := len(b64) / 4 * 3; n > maxImageBytes {
		return Image{MediaType: mediaType, Omitted: true, Bytes: n}
	}
	return Image{MediaType: mediaType, Data: b64}
}

// imageFromDataURL splits "data:<type>;base64,<data>" into an inline image.
func imageFromDataURL(v string) (Image, bool) {
	rest, ok := strings.CutPrefix(v, "data:")
	if !ok {
		return Image{}, false
	}
	meta, data, ok := strings.Cut(rest, ",")
	if !ok {
		return Image{}, false
	}
	mt, isB64 := strings.CutSuffix(meta, ";base64")
	if !isB64 {
		return Image{}, false
	}
	return inlineImage(mt, data), true
}

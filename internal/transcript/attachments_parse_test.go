package transcript

import (
	"reflect"
	"testing"
)

func TestParseAttachments(t *testing.T) {
	text := "what changed?\n\nImmagini allegate (aprile con lo strumento di lettura dei file):\n- C:\\home\\assets\\1797717455545-9f33cf91aa8ec6e9.png\n- D:/x/b.JPG\n<files_input>\nThe user attached 1 file(s).\n1. D:/x/a.txt (original name: a.txt)\n</files_input>"
	got, files, images := parseAttachments(text)
	if got != "what changed?" {
		t.Errorf("text = %q", got)
	}
	if want := []File{{Path: "D:/x/a.txt", Name: "a.txt"}}; !reflect.DeepEqual(files, want) {
		t.Errorf("files = %+v", files)
	}
	want := []Image{{Path: "C:/home/assets/1797717455545-9f33cf91aa8ec6e9.png", MediaType: "image/png"}, {Path: "D:/x/b.JPG", MediaType: "image/jpeg"}}
	if !reflect.DeepEqual(images, want) {
		t.Errorf("images = %+v", images)
	}
	// GodCLI sends wrap the text in <pasted_content>.
	wrapped := "\n\n<pasted_content id=\"9ac5\">\nhi\n\nImmagini allegate (aprile con lo strumento di lettura dei file):\n- C:/a/1797717455545-9f33cf91aa8ec6e9.png\n</pasted_content id=\"9ac5\">\n"
	if got, _, images := parseAttachments(wrapped); got != "hi" || len(images) != 1 {
		t.Errorf("wrapped = %q, %+v", got, images)
	}
	// Text that only mentions the heading in the middle is left alone.
	plain := "Immagini allegate (aprile con lo strumento di lettura dei file):\n- a.png\nand more text"
	if got, _, images := parseAttachments(plain); got != plain || images != nil {
		t.Errorf("plain = %q, %+v", got, images)
	}
}

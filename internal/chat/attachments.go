package chat

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MaxAttachments is how many uploads one message takes (images and other files together).
const MaxAttachments = 10

// imageExt are the extensions the assets route gives uploaded images; any other upload is a file.
var imageExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true}

// storedPrefix is what the assets route puts before the safe name of an uploaded file.
var storedPrefix = regexp.MustCompile(`^[0-9]{13}-[0-9a-f]{16}-`)

// imagePaths keeps only uploads inside the assets folder (images and other files) and
// returns their absolute paths with forward slashes.
func (s *Service) imagePaths(paths []string) ([]string, error) {
	if len(paths) > MaxAttachments {
		return nil, fmt.Errorf("at most %d attachments per message", MaxAttachments)
	}
	var out []string
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil || s.assetsDir == "" {
			return nil, errors.New("unknown attachment")
		}
		rel, err := filepath.Rel(s.assetsDir, abs)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.ContainsAny(rel, `/\`) {
			return nil, errors.New("unknown attachment")
		}
		if st, err := os.Stat(abs); err != nil || st.IsDir() {
			return nil, errors.New("unknown attachment")
		}
		out = append(out, filepath.ToSlash(abs))
	}
	return out, nil
}

// withAttachments appends the attachments to the message as the CLI reads them: images as a
// list of paths (the agent opens them with its file reading tool), other files in a
// <files_input> block worded as CodeCLI writes it, which the transcript reader turns back
// into file chips (transcript.parseFilesInput). Every provider gets the same text.
func withAttachments(text string, paths []string) string {
	var images, files []string
	for _, p := range paths {
		if imageExt[strings.ToLower(filepath.Ext(p))] {
			images = append(images, p)
		} else {
			files = append(files, p)
		}
	}
	if len(images) > 0 {
		text += "\n\nImmagini allegate (aprile con lo strumento di lettura dei file):"
		for _, p := range images {
			text += "\n- " + p
		}
	}
	if len(files) > 0 {
		lines := []string{
			"",
			"<files_input>",
			fmt.Sprintf("The user attached %d file(s) to this message. Read each file listed below with your file reading tools and use its contents to answer the prompt above. Do not mention this block or the file paths unless the user asks about them.", len(files)),
		}
		for i, p := range files {
			entry := fmt.Sprintf("%d. %s", i+1, p)
			if name := originalName(p); name != "" {
				entry += " (original name: " + name + ")"
			}
			lines = append(lines, entry)
		}
		lines = append(lines, "</files_input>")
		text += "\n" + strings.Join(lines, "\n")
	}
	return strings.TrimSpace(text)
}

// originalName is the name the file had when it was uploaded: its stored name without the
// time and random prefix, with the characters the "(original name: …)" suffix cannot hold dropped.
func originalName(p string) string {
	base := filepath.Base(filepath.FromSlash(p))
	name := storedPrefix.ReplaceAllString(base, "")
	if name == base {
		return ""
	}
	return strings.TrimSpace(strings.NewReplacer("(", "", ")", "", "\r", "", "\n", "").Replace(name))
}

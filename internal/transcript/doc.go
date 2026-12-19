// Package transcript reads Claude Code and Codex session transcripts (JSONL
// files) without ever loading a whole file into memory.
//
// # Design
//
// A transcript can reach hundreds of megabytes and grows one line at a time.
// The package therefore keeps an [Index]: for every line its byte offset and
// length, a couple of graph hashes, and the number of chat messages the line
// turns into. Building it streams the file once through a reusable buffer and
// classifies each line with a zero-allocation byte scanner (no JSON decode).
// A line the scanner cannot classify exactly is decoded once with the real
// normalizer, so the counts always agree with what [Index.ReadPage] returns.
//
// [Index.ReadPage] then parses only the lines of one page (plus the lines
// holding the tool results those messages need), with typed structs and
// json.RawMessage for the parts that are passed through untouched.
//
// [ReadMeta] answers "which session is this" from the head and the tail of the
// file only.
//
// The behaviour mirrors CodeCLI's readers (claude-sessions.provider.ts and
// codex-sessions.provider.ts): which rows are skipped, how the live branch of
// an edited conversation is chosen through parentUuid, how tool calls and
// results are paired, how usage is consolidated and how pages are cut from the
// newest end.
package transcript

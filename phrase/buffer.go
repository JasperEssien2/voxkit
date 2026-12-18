// Package phrase splits streaming text into speakable phrases. It is used to
// feed LLM output to TTS sentence by sentence (or clause by clause) as soon as
// each phrase is complete, and to assemble transcript fragments into sentences.
package phrase

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Default speech phrasing thresholds used by PushSpeechDelta.
const (
	DefaultMinClauseRunes = 24
	DefaultMaxPhraseRunes = 80
)

// Buffer accumulates streaming text and releases it as complete phrases.
// The zero value is ready to use. It is not safe for concurrent use.
type Buffer struct {
	// MinClauseRunes is the minimum phrase length at which a soft pause
	// (comma, semicolon, colon) ends a speech phrase. Zero uses
	// DefaultMinClauseRunes; a negative value disables soft-pause splitting.
	MinClauseRunes int
	// MaxPhraseRunes is the length after which unpunctuated speech text is
	// released at the next whitespace. Zero uses DefaultMaxPhraseRunes; a
	// negative value disables length-based splitting.
	MaxPhraseRunes int

	pending string
}

// Push appends a transcript fragment and returns every newly completed phrase.
// Text after the last pause punctuation remains buffered for the next call.
func (b *Buffer) Push(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if b.pending != "" && needsSpace(b.pending, text) {
		b.pending += " "
	}
	b.pending += text
	return b.releaseCompleted(isPausePunctuation, true)
}

// PushSpeechDelta appends an LLM delta and releases speakable phrases. Strong
// sentence punctuation always forms a boundary; commas and similar pauses form
// one only after enough words have accumulated. Very long unpunctuated text is
// released at whitespace so TTS can begin without waiting for a full sentence.
func (b *Buffer) PushSpeechDelta(delta string) []string {
	if delta == "" {
		return nil
	}
	b.pending += delta
	return b.releaseStreamingText(streamReleasePolicy{
		minimumClauseRunes: resolveLimit(b.MinClauseRunes, DefaultMinClauseRunes),
		maximumPhraseRunes: resolveLimit(b.MaxPhraseRunes, DefaultMaxPhraseRunes),
	})
}

// Flush releases the remaining delta text when the model finishes. It also
// resolves a trailing period that was held in case the next delta extended it
// into an ellipsis.
func (b *Buffer) Flush() []string {
	defer b.Reset()
	text := strings.TrimSpace(b.pending)
	if text == "" || !hasSentenceContent(text) {
		return nil
	}
	return []string{text}
}

type streamReleasePolicy struct {
	minimumClauseRunes int
	maximumPhraseRunes int
}

// releaseStreamingText is the shared scanner for display sentences and TTS
// phrases. The policy adds earlier, speech-friendly boundaries when requested.
func (b *Buffer) releaseStreamingText(policy streamReleasePolicy) []string {
	var completed []string
	start := 0
	for index := 0; index < len(b.pending); {
		char, size := utf8.DecodeRuneInString(b.pending[index:])
		end := index + size

		phraseRunes := 0
		if policy.minimumClauseRunes > 0 || policy.maximumPhraseRunes > 0 {
			phraseRunes = utf8.RuneCountInString(strings.TrimSpace(b.pending[start:end]))
		}
		if policy.minimumClauseRunes > 0 && isSoftSpeechBoundary(char) && phraseRunes >= policy.minimumClauseRunes {
			phrase := strings.TrimSpace(b.pending[start:end])
			if hasSentenceContent(phrase) {
				completed = append(completed, phrase)
			}
			start = end
			index = end
			continue
		}
		if policy.maximumPhraseRunes > 0 && unicode.IsSpace(char) && phraseRunes >= policy.maximumPhraseRunes {
			phrase := strings.TrimSpace(b.pending[start:end])
			if hasSentenceContent(phrase) {
				completed = append(completed, phrase)
			}
			start = end
			index = end
			continue
		}
		if !isSentencePunctuation(char) {
			index = end
			continue
		}

		runEnd, complete := sentenceBoundary(b.pending, index)
		if !complete {
			index = runEnd
			continue
		}
		phrase := strings.TrimSpace(b.pending[start:runEnd])
		if hasSentenceContent(phrase) {
			completed = append(completed, phrase)
		}
		start = runEnd
		index = runEnd
	}
	b.pending = b.pending[start:]
	return completed
}

func sentenceBoundary(text string, start int) (end int, complete bool) {
	char, size := utf8.DecodeRuneInString(text[start:])
	end = start + size
	if char == '.' && isDecimalPoint(text, start, end) {
		return end, false
	}
	startsWithPeriod := isPeriodPunctuation(char)
	periods := 0
	hasEllipsis := false
	hasStrongTerminator := false

	for {
		switch char {
		case '.', '。':
			periods++
		case '…':
			hasEllipsis = true
		case '?', '!', '？', '！':
			hasStrongTerminator = true
		}
		if end == len(text) {
			break
		}
		char, size = utf8.DecodeRuneInString(text[end:])
		if !isSentencePunctuation(char) {
			break
		}
		end += size
	}

	if !hasStrongTerminator && (hasEllipsis || periods > 1) {
		return end, false
	}
	// Keep closing quotes/brackets with the sentence they terminate. Otherwise
	// they become the prefix of the next TTS request and produce awkward speech.
	for end < len(text) {
		closer, closerSize := utf8.DecodeRuneInString(text[end:])
		if !isSentenceCloser(closer) {
			break
		}
		end += closerSize
	}
	// Hold a trailing period because the next model delta may extend it into
	// an ellipsis.
	return end, !(startsWithPeriod && end == len(text))
}

func isDecimalPoint(text string, start, end int) bool {
	if start == 0 || end >= len(text) {
		return false
	}
	previous, _ := utf8.DecodeLastRuneInString(text[:start])
	next, _ := utf8.DecodeRuneInString(text[end:])
	return unicode.IsDigit(previous) && unicode.IsDigit(next)
}

func isSentenceCloser(char rune) bool {
	switch char {
	case '\'', '"', '\u2019', '\u201d', ')', ']', '}', '\u3009', '\u300b', '\u300d', '\u300f', '\u3011':
		return true
	default:
		return false
	}
}

func (b *Buffer) releaseCompleted(isBoundary func(rune) bool, trimPending bool) []string {
	var completed []string
	start := 0
	for index, char := range b.pending {
		if !isBoundary(char) {
			continue
		}
		end := index + len(string(char))
		phrase := strings.TrimSpace(b.pending[start:end])
		if phrase != "" {
			completed = append(completed, phrase)
		}
		start = end
	}
	b.pending = b.pending[start:]
	if trimPending {
		b.pending = strings.TrimSpace(b.pending)
	}
	return completed
}

func isSentencePunctuation(char rune) bool {
	switch char {
	case '.', '?', '!', '。', '？', '！', '…':
		return true
	default:
		return false
	}
}

func isPeriodPunctuation(char rune) bool {
	return char == '.' || char == '。' || char == '…'
}

func isSoftSpeechBoundary(char rune) bool {
	switch char {
	case ',', ';', ':', '，', '；', '：':
		return true
	default:
		return false
	}
}

func hasSentenceContent(text string) bool {
	for _, char := range text {
		if !unicode.IsSpace(char) && !isSentencePunctuation(char) {
			return true
		}
	}
	return false
}

// Pending returns the incomplete text that has not reached pause punctuation.
func (b *Buffer) Pending() string { return b.pending }

// Reset discards incomplete text when its speech turn has ended.
func (b *Buffer) Reset() { b.pending = "" }

func needsSpace(left, right string) bool {
	last, _ := utf8.DecodeLastRuneInString(left)
	first, _ := utf8.DecodeRuneInString(right)
	return !unicode.IsSpace(last) && !unicode.IsSpace(first) && !isPausePunctuation(first)
}

func isPausePunctuation(char rune) bool {
	switch char {
	case '.', ',', '?', '!', ';', ':', '。', '，', '？', '！', '；', '：':
		return true
	default:
		return false
	}
}

func resolveLimit(value, fallback int) int {
	switch {
	case value == 0:
		return fallback
	case value < 0:
		return 0
	default:
		return value
	}
}

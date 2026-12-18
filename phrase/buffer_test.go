package phrase

import (
	"reflect"
	"testing"
)

func TestBufferWaitsForPausePunctuation(t *testing.T) {
	var buffer Buffer
	if got := buffer.Push("I need a little"); got != nil {
		t.Fatalf("expected no completed text, got %v", got)
	}
	if got := buffer.Push("more time."); !reflect.DeepEqual(got, []string{"I need a little more time."}) {
		t.Fatalf("unexpected completed text: %v", got)
	}
	if buffer.Pending() != "" {
		t.Fatalf("expected an empty remainder, got %q", buffer.Pending())
	}
}

func TestBufferReturnsEachPunctuatedPhraseAndKeepsRemainder(t *testing.T) {
	var buffer Buffer
	got := buffer.Push("Well, I am okay. Maybe")
	want := []string{"Well,", "I am okay."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if buffer.Pending() != "Maybe" {
		t.Fatalf("unexpected remainder %q", buffer.Pending())
	}
	buffer.Reset()
	if buffer.Pending() != "" {
		t.Fatal("reset did not discard the incomplete phrase")
	}
}

func TestBufferAcceptsPunctuationInItsOwnFragment(t *testing.T) {
	var buffer Buffer
	_ = buffer.Push("Are you there")
	if got := buffer.Push("?"); !reflect.DeepEqual(got, []string{"Are you there?"}) {
		t.Fatalf("unexpected completed text: %v", got)
	}
}

func TestBufferPushSpeechDeltaPreservesTokenBoundaries(t *testing.T) {
	var buffer Buffer
	if completed := buffer.PushSpeechDelta("Well, that sou"); len(completed) != 0 {
		t.Fatalf("expected incomplete delta to remain buffered, got %#v", completed)
	}
	if completed := buffer.PushSpeechDelta("nds hard. What "); len(completed) != 1 || completed[0] != "Well, that sounds hard." {
		t.Fatalf("unexpected completed sentence %#v", completed)
	}
	if completed := buffer.PushSpeechDelta("happened?"); len(completed) != 1 || completed[0] != "What happened?" {
		t.Fatalf("unexpected completed sentence %#v", completed)
	}
}

func TestBufferPushSpeechDeltaCarriesTextAfterLeadingPunctuation(t *testing.T) {
	var buffer Buffer
	if completed := buffer.PushSpeechDelta("Hello"); len(completed) != 0 {
		t.Fatalf("expected pending sentence, got %#v", completed)
	}
	completed := buffer.PushSpeechDelta(". Hi how")
	if !reflect.DeepEqual(completed, []string{"Hello."}) {
		t.Fatalf("unexpected completed sentences %#v", completed)
	}
	if buffer.Pending() != " Hi how" {
		t.Fatalf("expected following sentence to remain buffered, got %q", buffer.Pending())
	}
}

func TestBufferPushSpeechDeltaDiscardsStandaloneLeadingPunctuation(t *testing.T) {
	var buffer Buffer
	if completed := buffer.PushSpeechDelta(". Hi how"); len(completed) != 0 {
		t.Fatalf("expected no punctuation-only sentence, got %#v", completed)
	}
	if buffer.Pending() != " Hi how" {
		t.Fatalf("expected following text to remain buffered, got %q", buffer.Pending())
	}
}

func TestBufferPushSpeechDeltaDoesNotTreatSplitEllipsisAsTerminator(t *testing.T) {
	var buffer Buffer
	if completed := buffer.PushSpeechDelta("Wait."); len(completed) != 0 {
		t.Fatalf("expected trailing period to wait for lookahead, got %#v", completed)
	}
	if completed := buffer.PushSpeechDelta("."); len(completed) != 0 {
		t.Fatalf("expected partial ellipsis to remain buffered, got %#v", completed)
	}
	if completed := buffer.PushSpeechDelta(". I am listening"); len(completed) != 0 {
		t.Fatalf("expected ellipsis to remain part of the pending sentence, got %#v", completed)
	}
	if flushed := buffer.Flush(); !reflect.DeepEqual(flushed, []string{"Wait... I am listening"}) {
		t.Fatalf("unexpected flushed remainder %#v", flushed)
	}
}

func TestBufferPushSpeechDeltaEndsEllipsisPhraseAtLaterFullStop(t *testing.T) {
	var buffer Buffer
	if completed := buffer.PushSpeechDelta("Well... I think so. Next"); !reflect.DeepEqual(completed, []string{"Well... I think so."}) {
		t.Fatalf("unexpected completed sentence %#v", completed)
	}
	if buffer.Pending() != " Next" {
		t.Fatalf("expected next sentence to remain buffered, got %q", buffer.Pending())
	}
}

func TestBufferFlushResolvesTrailingPeriod(t *testing.T) {
	var buffer Buffer
	if completed := buffer.PushSpeechDelta("I understand."); len(completed) != 0 {
		t.Fatalf("expected period to wait for ellipsis lookahead, got %#v", completed)
	}
	if flushed := buffer.Flush(); !reflect.DeepEqual(flushed, []string{"I understand."}) {
		t.Fatalf("unexpected flushed sentence %#v", flushed)
	}
	if buffer.Pending() != "" {
		t.Fatalf("expected flush to reset the buffer, got %q", buffer.Pending())
	}
}

func TestBufferPushSpeechDeltaReleasesLongClauseAtComma(t *testing.T) {
	var buffer Buffer
	completed := buffer.PushSpeechDelta("That sounds like it has been weighing on you for quite a while, and I am listening")
	if !reflect.DeepEqual(completed, []string{"That sounds like it has been weighing on you for quite a while,"}) {
		t.Fatalf("unexpected speakable phrases %#v", completed)
	}
	if buffer.Pending() != " and I am listening" {
		t.Fatalf("unexpected pending speech text %q", buffer.Pending())
	}
}

func TestBufferPushSpeechDeltaKeepsShortClauseTogether(t *testing.T) {
	var buffer Buffer
	completed := buffer.PushSpeechDelta("Well, that sounds hard. More")
	if !reflect.DeepEqual(completed, []string{"Well, that sounds hard."}) {
		t.Fatalf("unexpected speakable phrases %#v", completed)
	}
	if buffer.Pending() != " More" {
		t.Fatalf("unexpected pending speech text %q", buffer.Pending())
	}
}

func TestBufferPushSpeechDeltaDoesNotSplitDecimal(t *testing.T) {
	var buffer Buffer
	completed := buffer.PushSpeechDelta("It measured 3.14 meters. Next")
	if !reflect.DeepEqual(completed, []string{"It measured 3.14 meters."}) {
		t.Fatalf("unexpected completed phrases %#v", completed)
	}
	if buffer.Pending() != " Next" {
		t.Fatalf("unexpected pending speech text %q", buffer.Pending())
	}
}

func TestBufferPushSpeechDeltaKeepsClosingQuoteWithSentence(t *testing.T) {
	var buffer Buffer
	completed := buffer.PushSpeechDelta("She said \"I understand.\" Then paused")
	if !reflect.DeepEqual(completed, []string{"She said \"I understand.\""}) {
		t.Fatalf("unexpected completed phrases %#v", completed)
	}
	if buffer.Pending() != " Then paused" {
		t.Fatalf("unexpected pending speech text %q", buffer.Pending())
	}
}

func TestBufferCustomPolicySplitsSoftPausesEarlier(t *testing.T) {
	buffer := Buffer{MinClauseRunes: 5}
	got := buffer.PushSpeechDelta("Okay then, let us begin")
	if !reflect.DeepEqual(got, []string{"Okay then,"}) {
		t.Fatalf("expected an early clause split, got %#v", got)
	}

	var defaults Buffer
	if got := defaults.PushSpeechDelta("Okay then, let us begin"); got != nil {
		t.Fatalf("the default policy should hold a short clause, got %#v", got)
	}
}

func TestBufferNegativeLimitsDisableSplitting(t *testing.T) {
	buffer := Buffer{MinClauseRunes: -1, MaxPhraseRunes: -1}
	long := "this is a long run of words without any punctuation, and it keeps going well past the usual phrase limit without stopping"
	if got := buffer.PushSpeechDelta(long); got != nil {
		t.Fatalf("disabled limits should only split on sentence punctuation, got %#v", got)
	}
	if got := buffer.Flush(); !reflect.DeepEqual(got, []string{long}) {
		t.Fatalf("flush should release everything, got %#v", got)
	}
}

func TestBufferMaxPhraseReleasesLongUnpunctuatedText(t *testing.T) {
	buffer := Buffer{MaxPhraseRunes: 10}
	got := buffer.PushSpeechDelta("one two three four five ")
	if len(got) == 0 || len([]rune(got[0])) < 10 {
		t.Fatalf("expected a length-based split, got %#v", got)
	}
}

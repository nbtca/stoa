package sfu

import (
	"strings"
	"testing"
)

func TestParseClientMessageAccepts(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"join", `{"type":"join","room":"team-1","name":"Ada"}`},
		{"join with 64-character CJK name", `{"type":"join","room":"a","name":"` + strings.Repeat("名", 64) + `"}`},
		{"publisher offer", `{"type":"offer","target":"pub","sdp":"v=0"}`},
		{"subscriber answer", `{"type":"answer","target":"sub","sdp":"v=0"}`},
		{"chat of 2000 CJK characters", `{"type":"chat","text":"` + strings.Repeat("字", 2000) + `"}`},
		{"lowered hand", `{"type":"hand","hand":false}`},
		{"state", `{"type":"state","micOff":true,"cameraOff":false}`},
		{"mute", `{"type":"mute","id":"x"}`},
		{"remove", `{"type":"remove","id":"x"}`},
		{"end", `{"type":"end"}`},
		{"stop-share", `{"type":"stop-share"}`},
		{"offer with sources", `{"type":"offer","target":"pub","sdp":"v=0","sources":{"a":"camera","b":"screen","c":"screen-audio","d":"microphone"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseClientMessage([]byte(tt.in)); err != nil {
				t.Errorf("parseClientMessage(%s) = %v, want nil", tt.in, err)
			}
		})
	}
}

func TestParseClientMessageRejects(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"malformed JSON", `{"type":`},
		{"unknown type", `{"type":"kick"}`},
		{"uppercase room", `{"type":"join","room":"Team","name":"Ada"}`},
		{"room starting with hyphen", `{"type":"join","room":"-a","name":"Ada"}`},
		{"room with path separator", `{"type":"join","room":"a/b","name":"Ada"}`},
		{"room of 64 characters", `{"type":"join","room":"` + strings.Repeat("a", 64) + `","name":"Ada"}`},
		{"empty name", `{"type":"join","room":"a","name":""}`},
		{"name of 65 characters", `{"type":"join","room":"a","name":"` + strings.Repeat("名", 65) + `"}`},
		{"offer to subscriber", `{"type":"offer","target":"sub","sdp":"v=0"}`},
		{"answer to publisher", `{"type":"answer","target":"pub","sdp":"v=0"}`},
		{"offer without sdp", `{"type":"offer","target":"pub"}`},
		{"empty chat", `{"type":"chat","text":""}`},
		{"whitespace chat", `{"type":"chat","text":" \n "}`},
		{"chat of 2001 characters", `{"type":"chat","text":"` + strings.Repeat("字", 2001) + `"}`},
		{"hand without state", `{"type":"hand"}`},
		{"state without cameraOff", `{"type":"state","micOff":true}`},
		{"mute without id", `{"type":"mute"}`},
		{"remove without id", `{"type":"remove"}`},
		{"unknown source", `{"type":"offer","target":"pub","sdp":"v=0","sources":{"a":"window"}}`},
		{"source for empty track ID", `{"type":"offer","target":"pub","sdp":"v=0","sources":{"":"screen"}}`},
		{"more sources than tracks allowed", `{"type":"offer","target":"pub","sdp":"v=0","sources":{"a":"camera","b":"camera","c":"camera","d":"camera","e":"camera"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseClientMessage([]byte(tt.in)); err == nil {
				t.Errorf("parseClientMessage(%s) = nil, want an error", tt.in)
			}
		})
	}
}

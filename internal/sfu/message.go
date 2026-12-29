package sfu

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Message is the signalling envelope exchanged over the WebSocket in both directions.
type Message struct {
	Type   string `json:"type"`
	Room   string `json:"room,omitempty"`
	Name   string `json:"name,omitempty"`
	ID     string `json:"id,omitempty"`
	Target string `json:"target,omitempty"`
	SDP    string `json:"sdp,omitempty"`
	// Sources maps the track IDs in a publisher offer to what they capture. A track
	// missing from it is taken as the camera or microphone, by kind.
	Sources map[string]string `json:"sources,omitempty"`
	// Track and Layer select a simulcast layer: Track is a track ID of the publisher named
	// by ID. Layer -1 pauses the track's video for this subscriber, as for a hidden tile.
	Track string `json:"track,omitempty"`
	Layer *int   `json:"layer,omitempty"`
	// Priority ranks a visible camera for this viewer only.
	Priority string     `json:"priority,omitempty"`
	Peers    []PeerInfo `json:"peers,omitempty"`
	// Self describes the receiving participant in a joined message.
	Self *PeerInfo `json:"self,omitempty"`
	// Peer describes the participant in a peer-joined message.
	Peer *PeerInfo `json:"peer,omitempty"`
	// Recording is true in a joined message when the room records audio.
	Recording bool `json:"recording,omitempty"`
	// Text is a chat message.
	Text string `json:"text,omitempty"`
	// Resume in a joined message is a secret for this session. A later join that carries
	// it takes over this session's place in the room, ending it at once, so a client that
	// lost its connection does not appear twice.
	Resume string `json:"resume,omitempty"`
	// Hand is whether the participant named by ID has a raised hand.
	Hand *bool `json:"hand,omitempty"`
	// MicOff and CameraOff, in a join or state message, say whether the participant
	// named by ID has turned off their microphone or camera. A join without them means on.
	MicOff    *bool `json:"micOff,omitempty"`
	CameraOff *bool `json:"cameraOff,omitempty"`
	// Layers, in a layers message to a publisher, says per simulcast layer of the video
	// track named by Track whether anyone receives it, lowest first. The publisher stops
	// encoding the others.
	Layers []bool `json:"layers,omitempty"`
	Error  string `json:"error,omitempty"`
}

// PeerInfo describes another participant in the room.
type PeerInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Hand bool   `json:"hand,omitempty"`
	// Verified is true for a participant signed in through the configured provider.
	Verified  bool `json:"verified,omitempty"`
	Moderator bool `json:"moderator,omitempty"`
	MicOff    bool `json:"micOff,omitempty"`
	CameraOff bool `json:"cameraOff,omitempty"`
}

const (
	targetPub = "pub"
	targetSub = "sub"

	maxNameLen   = 64
	maxResumeLen = 64
	maxChatLen   = 2000
)

const (
	sourceCamera      = "camera"
	sourceMicrophone  = "microphone"
	sourceScreen      = "screen"
	sourceScreenAudio = "screen-audio"
)

func validSource(s string) bool {
	switch s {
	case sourceCamera, sourceMicrophone, sourceScreen, sourceScreenAudio:
		return true
	}
	return false
}

// streamID is the stream a subscriber receives a track in. Camera and microphone share
// the owner's ID; screen tracks use the owner's ID with "-screen" appended.
// Participant IDs never contain a hyphen.
func streamID(owner, source string) string {
	if source == sourceScreen || source == sourceScreenAudio {
		return owner + "-screen"
	}
	return owner
}

var roomPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func parseClientMessage(data []byte) (Message, error) {
	var m Message
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("invalid JSON: %w", err)
	}
	switch m.Type {
	case "join":
		if !roomPattern.MatchString(m.Room) {
			return m, fmt.Errorf("room %q must be 1 to 63 lowercase letters, digits, or hyphens", m.Room)
		}
		if m.Name == "" || utf8.RuneCountInString(m.Name) > maxNameLen {
			return m, fmt.Errorf("name must be 1 to %d characters", maxNameLen)
		}
		if len(m.Resume) > maxResumeLen {
			return m, fmt.Errorf("resume must be at most %d bytes", maxResumeLen)
		}
	case "offer":
		if m.Target != targetPub || m.SDP == "" {
			return m, fmt.Errorf("offer needs target %q and an sdp", targetPub)
		}
		if len(m.Sources) > maxTracks {
			return m, fmt.Errorf("offer sources name more than %d tracks", maxTracks)
		}
		for id, source := range m.Sources {
			if id == "" || !validSource(source) {
				return m, fmt.Errorf("source %q of track %q must be one of camera, microphone, screen, screen-audio", source, id)
			}
		}
	case "answer":
		if m.Target != targetSub || m.SDP == "" {
			return m, fmt.Errorf("answer needs target %q and an sdp", targetSub)
		}
	case "layer":
		if m.Priority != "" && m.Priority != "speaker" && m.Priority != "pinned" {
			return m, fmt.Errorf("layer priority must be speaker or pinned when present")
		}
		if m.ID == "" || m.Track == "" || m.Layer == nil || *m.Layer < layerPaused || *m.Layer >= numLayers {
			return m, fmt.Errorf("layer needs id, track, and a layer from %d to %d", layerPaused, numLayers-1)
		}
	case "chat":
		if strings.TrimSpace(m.Text) == "" || utf8.RuneCountInString(m.Text) > maxChatLen {
			return m, fmt.Errorf("chat text must be 1 to %d characters", maxChatLen)
		}
	case "hand":
		if m.Hand == nil {
			return m, fmt.Errorf("hand needs a hand field")
		}
	case "state":
		if m.MicOff == nil || m.CameraOff == nil {
			return m, fmt.Errorf("state needs micOff and cameraOff fields")
		}
	case "mute", "remove":
		if m.ID == "" {
			return m, fmt.Errorf("%s needs the id of a participant", m.Type)
		}
	case "end", "stop-share":
	default:
		return m, fmt.Errorf("unknown message type %q", m.Type)
	}
	return m, nil
}

package main

import (
	"time"

	"github.com/pion/rtp"
)

// MediaUnit represents a unit of media (video or audio) ready for transmission
type MediaUnit struct {
	IsVideo    bool
	Timestamp  uint32
	NTP        time.Time
	RTPPackets []*rtp.Packet
	H264NALUs  [][]byte // For video
	OpusFrames [][]byte // For audio
}

// CodecProcessor defines the interface for processing codec-specific RTP packets
type CodecProcessor interface {
	ProcessPacket(pkt *rtp.Packet, pts int64) (*MediaUnit, error)
}


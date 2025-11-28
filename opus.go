package main

import (
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"
)


type OpusProcessor struct {
	format           *format.Opus
	currentTimestamp uint32
	logger           Logger
}


func NewOpusProcessor(format *format.Opus, opts OpusOptions) (*OpusProcessor, error) {
	
	opts.Logger.Info("  ✓ Opus audio codec detected\n")

	return &OpusProcessor{
		format: format,
		logger: opts.Logger,
	}, nil
}


func (p *OpusProcessor) ProcessPacket(pkt *rtp.Packet, pts int64) (*MediaUnit, error) {

	newPkt := &rtp.Packet{
		Header:  pkt.Header,
		Payload: pkt.Payload,
	}

	// CRITICAL: Recompute timestamp from scratch for Chrome compatibility
	// Chrome requires exact timestamps based on packet duration
	oldTs := newPkt.Timestamp
	newPkt.Timestamp = p.currentTimestamp

	// Calculate exact duration from Opus TOC byte
	duration := opusPacketDuration(pkt.Payload)
	p.currentTimestamp += uint32(duration)

	p.logger.Debug("  [Opus] Packet processed (orig_ts=%d, new_ts=%d, duration=%d, pts=%d)\n",
		oldTs, newPkt.Timestamp, duration, pts)

	return &MediaUnit{
		IsVideo:    false,
		Timestamp:  newPkt.Timestamp,
		NTP:        time.Now(),
		RTPPackets: []*rtp.Packet{newPkt},
		OpusFrames: [][]byte{pkt.Payload},
	}, nil
}

// opusPacketDuration calculates Opus packet duration from TOC byte
func opusPacketDuration(payload []byte) int {
	if len(payload) < 1 {
		return 960 // Default 20ms @ 48kHz
	}

	toc := payload[0]

	// Frame size from TOC byte (simplified)
	frameSize := []int{480, 960, 1920, 2880}[(toc>>3)&0x3]

	// Check for multiple frames in packet
	code := toc & 0x3
	if code == 0 {
		return frameSize
	} else if code == 3 {
		// Multiple frames - read count
		if len(payload) < 2 {
			return frameSize
		}
		return frameSize * int(payload[1]&0x3F)
	}

	return frameSize * 2
}


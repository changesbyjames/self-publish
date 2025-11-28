package main

import (
	"bytes"
	"fmt"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph264"
	"github.com/pion/rtp"
)

// H264Processor handles H.264 video codec processing
type H264Processor struct {
	format  *format.H264
	decoder *rtph264.Decoder
	encoder *rtph264.Encoder

	// Track parameters
	lastSPS []byte
	lastPPS []byte

	// Track state
	sentKeyframe bool
	packetCount  int

	logger Logger
}

// NewH264Processor creates a new H.264 processor
func NewH264Processor(format *format.H264, opts H264Options) (*H264Processor, error) {
	logger := opts.Logger
	if logger == nil {
		logger = NewLogger(true)
	}

	// Always use decoder to extract NALUs properly
	decoder, err := format.CreateDecoder()
	if err != nil {
		return nil, fmt.Errorf("failed to create H.264 decoder: %w", err)
	}

	encoder := &rtph264.Encoder{
		PayloadType:    96,
		PayloadMaxSize: opts.PayloadMaxSize,
	}
	encoder.Init()

	processor := &H264Processor{
		format:  format,
		decoder: decoder,
		encoder: encoder,
		logger:  logger,
	}

	// Store SPS/PPS from the format
	if len(format.SPS) > 0 {
		processor.lastSPS = format.SPS
		logger.Info("    - Stored SPS from stream description\n")
	}
	if len(format.PPS) > 0 {
		processor.lastPPS = format.PPS
		logger.Info("    - Stored PPS from stream description\n")
	}

	logger.Info("  ✓ H.264 video codec detected and configured\n")
	logger.Info("    - SPS/PPS from format: %d, %d bytes\n", len(format.SPS), len(format.PPS))
	logger.Info("    - Payload max size: %d bytes\n", opts.PayloadMaxSize)

	return processor, nil
}

// ProcessPacket processes an H.264 RTP packet and returns a MediaUnit if ready
func (p *H264Processor) ProcessPacket(pkt *rtp.Packet, pts int64) (*MediaUnit, error) {
	p.packetCount++

	// ALWAYS decode to extract NALUs properly - don't pass through raw packets
	nalus, err := p.decoder.Decode(pkt)
	if err != nil {
		// Might need more packets (fragmented) - this is normal
		if p.packetCount%100 == 0 {
			p.logger.Debug("  [H264] Waiting for complete NALUs (packet #%d)...\n", p.packetCount)
		}
		return nil, err
	}

	// Log the NALU types received
	if p.packetCount <= 10 || p.packetCount%50 == 0 {
		var naluTypes []string
		for _, nalu := range nalus {
			if len(nalu) > 0 {
				naluType := nalu[0] & 0x1F
				typeNames := map[byte]string{
					1: "P-frame", 2: "PartA", 3: "PartB", 4: "PartC",
					5: "IDR", 6: "SEI", 7: "SPS", 8: "PPS", 9: "AUD",
				}
				if name, ok := typeNames[naluType]; ok {
					naluTypes = append(naluTypes, name)
				} else {
					naluTypes = append(naluTypes, fmt.Sprintf("Type%d", naluType))
				}
			}
		}
		p.logger.Debug("  [H264] Packet #%d decoded: %v (ts=%d)\n", p.packetCount, naluTypes, pkt.Timestamp)
	}

	// Remux NALUs (filter and add SPS/PPS for keyframes)
	nalus, isKeyframe := p.remuxNALUs(nalus)
	if nalus == nil {
		return nil, fmt.Errorf("no NALUs after remuxing")
	}

	// Don't send anything until we have a keyframe
	if !p.sentKeyframe && !isKeyframe {
		if p.packetCount%30 == 0 {
			p.logger.Debug("  [H264] Waiting for keyframe before starting stream (packet #%d)...\n", p.packetCount)
		}
		return nil, fmt.Errorf("waiting for keyframe")
	}

	// Re-encode NALUs → small RTP packets
	rtpPackets, err := p.encoder.Encode(nalus)
	if err != nil {
		return nil, fmt.Errorf("H.264 encoding failed: %w", err)
	}

	// Preserve original timestamp
	for _, newPkt := range rtpPackets {
		newPkt.Timestamp = pkt.Timestamp
	}

	if isKeyframe {
		p.sentKeyframe = true
		p.logger.Info("  [H264] ✓ KEYFRAME sent! %d NALUs → %d RTP packets (ts=%d)\n",
			len(nalus), len(rtpPackets), pkt.Timestamp)
	} else if p.packetCount%50 == 0 {
		p.logger.Debug("  [H264] Frame #%d: %d NALUs → %d RTP packets (ts=%d)\n",
			p.packetCount, len(nalus), len(rtpPackets), pkt.Timestamp)
	}

	return &MediaUnit{
		IsVideo:    true,
		Timestamp:  pkt.Timestamp,
		NTP:        time.Now(),
		RTPPackets: rtpPackets,
		H264NALUs:  nalus,
	}, nil
}

// remuxNALUs filters and processes NALUs, adding SPS/PPS for keyframes
func (p *H264Processor) remuxNALUs(nalus [][]byte) ([][]byte, bool) {
	isKeyFrame := false
	var filtered [][]byte

	// First pass: check for keyframe and filter
	for _, nalu := range nalus {
		if len(nalu) == 0 {
			continue
		}

		naluType := nalu[0] & 0x1F

		switch naluType {
		case 7: // SPS
			if !bytes.Equal(p.lastSPS, nalu) {
				p.lastSPS = nalu
				p.logger.Debug("    [H264] NEW SPS received (size=%d bytes)\n", len(nalu))
			}
			continue
		case 8: // PPS
			if !bytes.Equal(p.lastPPS, nalu) {
				p.lastPPS = nalu
				p.logger.Debug("    [H264] NEW PPS received (size=%d bytes)\n", len(nalu))
			}
			continue
		case 9: // AUD (Access Unit Delimiter)
			continue
		case 5: // IDR (keyframe)
			isKeyFrame = true
			p.logger.Info("    [H264] ⚡ IDR KEYFRAME detected! (size=%d bytes)\n", len(nalu))
			filtered = append(filtered, nalu)
		default:
			filtered = append(filtered, nalu)
		}
	}

	if len(filtered) == 0 {
		return nil, false
	}

	// CRITICAL: For keyframes, ALWAYS prepend SPS/PPS
	// This is required for Chrome to initialize the decoder
	if isKeyFrame {
		if p.lastSPS == nil || p.lastPPS == nil {
			p.logger.Error("    [H264] ERROR: Keyframe but missing SPS/PPS!\n")
			return nil, false
		}
		p.logger.Debug("    [H264] Prepending SPS (%d bytes) + PPS (%d bytes) to keyframe\n",
			len(p.lastSPS), len(p.lastPPS))
		filtered = append([][]byte{p.lastSPS, p.lastPPS}, filtered...)
	}

	return filtered, isKeyFrame
}


package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Pipeline orchestrates the RTSP-to-WHIP media streaming
type Pipeline struct {
	config Config

	rtspClient *RTSPClient
	whipClient *WHIPClient

	unitChannel chan *MediaUnit

	ctx          context.Context
	cancel       context.CancelFunc
	shutdownOnce sync.Once
	logger       Logger
}

// NewPipeline creates a new streaming pipeline
func NewPipeline(cfg Config) *Pipeline {
	ctx, cancel := context.WithCancel(context.Background())

	logger := cfg.Logger
	if logger == nil {
		logger = NewLogger(true)
	}

	return &Pipeline{
		config:      cfg,
		unitChannel: make(chan *MediaUnit, cfg.ChannelBufferSize),
		ctx:         ctx,
		cancel:      cancel,
		logger:      logger,
	}
}

// Start initializes and starts the streaming pipeline
func (p *Pipeline) Start() error {
	// 1. Connect to RTSP source
	p.logger.Println("Step 1: Connecting to RTSP source...")
	if err := p.connectRTSP(); err != nil {
		return fmt.Errorf("failed to connect to RTSP: %w", err)
	}
	p.logger.Println("✓ RTSP connection established")
	p.logger.Println("")

	// 2. Create WHIP connection to Cloudflare
	p.logger.Println("Step 2: Creating WHIP connection to Cloudflare...")
	if err := p.connectWHIP(); err != nil {
		return fmt.Errorf("failed to connect via WHIP: %w", err)
	}
	p.logger.Println("✓ WHIP connection established")
	p.logger.Println("")

	// 3. Start media processor
	p.logger.Println("Step 3: Starting media processor...")
	go p.processMedia()
	p.logger.Println("✓ Media processor started")
	p.logger.Println("")

	// 4. Start receiving RTSP packets
	p.logger.Println("Step 4: Starting RTSP packet reception...")
	p.logger.Println("📡 Streaming live! Press Ctrl+C to stop gracefully.")
	p.logger.Println("")

	return nil
}


func (p *Pipeline) connectRTSP() error {
	rtspOpts := DefaultRTSPOptions(p.logger)
	p.rtspClient = NewRTSPClient(p.config.RTSPSourceURL, rtspOpts)

	if err := p.rtspClient.Connect(p.ctx); err != nil {
		return err
	}

	// Setup codec processors
	h264Opts := DefaultH264Options(p.config.PayloadMaxSize, p.logger)
	opusOpts := DefaultOpusOptions(p.logger)

	if err := p.rtspClient.SetupProcessors(h264Opts, opusOpts); err != nil {
		return err
	}

	return nil
}


func (p *Pipeline) connectWHIP() error {
	whipOpts := DefaultWHIPOptions(p.logger)
	p.whipClient = NewWHIPClient(whipOpts)

	hasVideo := p.rtspClient.HasVideo()
	hasAudio := p.rtspClient.HasAudio()

	if err := p.whipClient.Connect(p.config.WHIPPublishURL, hasVideo, hasAudio); err != nil {
		return err
	}

	return nil
}

// ReceiveRTSP starts receiving RTSP stream
func (p *Pipeline) ReceiveRTSP() error {
	return p.rtspClient.Receive(p.ctx, p.unitChannel)
}

// processMedia processes incoming media units and sends them to WebRTC
func (p *Pipeline) processMedia() {
	var lastVideoPTS int64
	var lastAudioPTS int64
	var videoPacketCount, audioPacketCount int

	p.logger.Println("Media processor running and waiting for packets...")

	for {
		select {
		case unit, ok := <-p.unitChannel:
			if !ok {
				// Channel closed, exit
				return
			}

			// B-FRAME DETECTION: Reject streams with non-monotonic timestamps
			if unit.IsVideo {
				videoPacketCount++
				if unit.Timestamp != 0 && int64(unit.Timestamp) < lastVideoPTS {
					p.logger.Error("ERROR: B-frames detected! WebRTC doesn't support them.\n")
					p.logger.Error("Video PTS went backwards: %d → %d\n", lastVideoPTS, unit.Timestamp)
					panic("B-frames not supported")
				}
				lastVideoPTS = int64(unit.Timestamp)

				if videoPacketCount%100 == 0 {
					p.logger.Debug("[Stats] Processed %d video packets, %d audio packets\n",
						videoPacketCount, audioPacketCount)
				}
			} else {
				audioPacketCount++
				if unit.Timestamp != 0 && int64(unit.Timestamp) < lastAudioPTS {
					p.logger.Warn("WARNING: Audio PTS non-monotonic: %d → %d\n",
						lastAudioPTS, unit.Timestamp)
				}
				lastAudioPTS = int64(unit.Timestamp)
			}

			// Send to WebRTC connection
			if err := p.whipClient.SendMedia(unit); err != nil {
				p.logger.Error("ERROR: Failed to send media: %v\n", err)
			}

		case <-p.ctx.Done():
			// Context cancelled, exit
			return
		}
	}
}

// Shutdown gracefully shuts down the pipeline
func (p *Pipeline) Shutdown() {
	p.shutdownOnce.Do(func() {
		p.logger.Println("\n=== Shutting Down ===")

		// 1. Stop accepting new packets
		p.logger.Println("  Stopping packet reception...")
		p.cancel()

		// 2. Close RTSP connection
		if p.rtspClient != nil {
			p.logger.Println("  Closing RTSP connection...")
			if err := p.rtspClient.Close(); err != nil {
				p.logger.Warn("  ⚠ Failed to close RTSP: %v\n", err)
			} else {
				p.logger.Println("  ✓ RTSP connection closed")
			}
		}

		// 3. Close WHIP connection (includes DELETE to resource)
		if p.whipClient != nil {
			if err := p.whipClient.Close(); err != nil {
				p.logger.Warn("  ⚠ Failed to close WHIP: %v\n", err)
			}
		}

		// 4. Close channel (will stop processMedia goroutine)
		if p.unitChannel != nil {
			close(p.unitChannel)
		}

		p.logger.Println("\n✅ Shutdown complete!")
	})
}

// Context returns the pipeline's context
func (p *Pipeline) Context() context.Context {
	return p.ctx
}

// WaitForShutdown waits for the RTSP reception to complete or timeout
func (p *Pipeline) WaitForShutdown(rtspDone <-chan error, timeout time.Duration) {
	select {
	case <-rtspDone:
		p.logger.Println("\n✓ RTSP reception ended")
	case <-time.After(timeout):
		p.logger.Println("\n⚠ RTSP reception timeout")
	}
}


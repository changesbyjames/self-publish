package main

import (
	"context"
	"fmt"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"
)

// RTSPClient manages RTSP connection and media reception
type RTSPClient struct {
	sourceURL string
	opts      RTSPOptions

	client *gortsplib.Client
	desc   *description.Session

	h264Processor *H264Processor
	opusProcessor *OpusProcessor

	outputChannel chan<- *MediaUnit
	logger        Logger
}

// NewRTSPClient creates a new RTSP client
func NewRTSPClient(sourceURL string, opts RTSPOptions) *RTSPClient {
	logger := opts.Logger
	if logger == nil {
		logger = NewLogger(true)
	}

	return &RTSPClient{
		sourceURL: sourceURL,
		opts:      opts,
		logger:    logger,
	}
}

// Connect establishes connection to RTSP source and sets up media tracks
func (r *RTSPClient) Connect(ctx context.Context) error {
	r.logger.Info("  Parsing RTSP URL...\n")

	// Use gortsplib's base package to parse
	u, err := base.ParseURL(r.sourceURL)
	if err != nil {
		return fmt.Errorf("failed to parse URL: %w", err)
	}
	r.logger.Info("  ✓ URL parsed successfully\n")
	r.logger.Info("    Scheme: %s, Host: %s, Path: %s\n", u.Scheme, u.Host, u.Path)

	// Check for embedded credentials
	if u.User != nil {
		username := u.User.Username()
		r.logger.Info("  Found credentials in URL (username: %s)\n", username)
	}

	// Create RTSP client - MUST set Scheme and Host before Start()!
	// gortsplib automatically handles authentication when credentials are in the URL
	r.client = &gortsplib.Client{
		Scheme:       u.Scheme, // CRITICAL: Must be set before Start()
		Host:         u.Host,    // CRITICAL: Must be set before Start()
		ReadTimeout:  r.opts.ReadTimeout,
		WriteTimeout: r.opts.WriteTimeout,
	}

	// Start the client (connects to the server)
	r.logger.Info("  Connecting to %s://%s...\n", u.Scheme, u.Host)
	if err := r.client.Start(); err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}
	r.logger.Info("  ✓ Connected successfully\n")

	// Get stream description (DESCRIBE)
	r.logger.Info("  Sending DESCRIBE request...\n")
	desc, _, err := r.client.Describe(u)
	if err != nil {
		return fmt.Errorf("DESCRIBE failed: %w", err)
	}
	r.desc = desc
	r.logger.Info("  ✓ Received stream description with %d media track(s)\n", len(desc.Medias))

	// Log media types detected
	for i, media := range desc.Medias {
		r.logger.Info("    Track %d: %s (%d formats)\n", i, media.Type, len(media.Formats))
	}

	// Setup all media (SETUP - negotiates RTP/RTCP ports)
	r.logger.Info("  Setting up media tracks...\n")
	if err := r.client.SetupAll(desc.BaseURL, desc.Medias); err != nil {
		return fmt.Errorf("SETUP failed: %w", err)
	}
	r.logger.Info("  ✓ Media tracks configured\n")

	return nil
}

// SetupProcessors initializes codec processors based on detected formats
func (r *RTSPClient) SetupProcessors(h264Opts H264Options, opusOpts OpusOptions) error {
	r.logger.Info("  Detecting codecs...\n")

	for _, media := range r.desc.Medias {
		r.logger.Info("    Media type: %s\n", media.Type)
		for _, forma := range media.Formats {
			r.logger.Info("      Format: %T\n", forma)
			switch f := forma.(type) {
			case *format.H264:
				processor, err := NewH264Processor(f, h264Opts)
				if err != nil {
					return err
				}
				r.h264Processor = processor

			case *format.Opus:
				processor, err := NewOpusProcessor(f, opusOpts)
				if err != nil {
					return err
				}
				r.opusProcessor = processor

			default:
				r.logger.Warn("  ⚠ Unsupported codec: %T (will be ignored)\n", forma)
			}
		}
	}

	return nil
}

// Receive starts receiving RTSP stream and processes packets
func (r *RTSPClient) Receive(ctx context.Context, output chan<- *MediaUnit) error {
	r.outputChannel = output

	// Register packet handlers for each media
	for _, media := range r.desc.Medias {
		for _, forma := range media.Formats {
			r.setupPacketHandler(media, forma)
		}
	}

	// Start playing (PLAY)
	if _, err := r.client.Play(nil); err != nil {
		return err
	}

	r.logger.Println("Receiving RTSP stream...")

	// Block and receive packets
	return r.client.Wait()
}

// setupPacketHandler registers RTP packet handlers for different codecs
func (r *RTSPClient) setupPacketHandler(media *description.Media, forma format.Format) {
	switch forma.(type) {
	case *format.H264:
		// Register H.264 RTP packet handler
		r.client.OnPacketRTP(media, forma, func(pkt *rtp.Packet) {
			pts, _ := r.client.PacketPTS(media, pkt)
			r.handleH264Packet(pkt, pts)
		})

	case *format.Opus:
		// Register Opus RTP packet handler
		r.client.OnPacketRTP(media, forma, func(pkt *rtp.Packet) {
			pts, _ := r.client.PacketPTS(media, pkt)
			r.handleOpusPacket(pkt, pts)
		})
	}
}

// handleH264Packet processes H.264 RTP packets
func (r *RTSPClient) handleH264Packet(pkt *rtp.Packet, pts int64) {
	if r.h264Processor == nil {
		return
	}

	unit, err := r.h264Processor.ProcessPacket(pkt, pts)
	if err != nil {
		// Most errors are normal (waiting for complete NALUs or keyframe)
		return
	}

	if r.outputChannel != nil {
		r.outputChannel <- unit
	}
}

// handleOpusPacket processes Opus RTP packets
func (r *RTSPClient) handleOpusPacket(pkt *rtp.Packet, pts int64) {
	if r.opusProcessor == nil {
		return
	}

	unit, err := r.opusProcessor.ProcessPacket(pkt, pts)
	if err != nil {
		r.logger.Error("ERROR: Opus processing failed: %v\n", err)
		return
	}

	if r.outputChannel != nil {
		r.outputChannel <- unit
	}
}

// Close closes the RTSP connection
func (r *RTSPClient) Close() error {
	if r.client != nil {
		r.client.Close()
		return nil
	}
	return nil
}

// HasVideo returns true if H.264 video processor is available
func (r *RTSPClient) HasVideo() bool {
	return r.h264Processor != nil
}

// HasAudio returns true if Opus audio processor is available
func (r *RTSPClient) HasAudio() bool {
	return r.opusProcessor != nil
}


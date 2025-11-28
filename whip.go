package main

import (
	"bytes"
	"fmt"
	"net/http"
	"time"

	"github.com/pion/webrtc/v4"
)

// WHIPClient manages WebRTC/WHIP connection for publishing
type WHIPClient struct {
	opts WHIPOptions

	peerConn    *webrtc.PeerConnection
	videoTrack  *webrtc.TrackLocalStaticRTP
	audioTrack  *webrtc.TrackLocalStaticRTP
	resourceURL string
	logger      Logger
}

// NewWHIPClient creates a new WHIP client
func NewWHIPClient(opts WHIPOptions) *WHIPClient {
	logger := opts.Logger
	if logger == nil {
		logger = NewLogger(true)
	}

	return &WHIPClient{
		opts:   opts,
		logger: logger,
	}
}

// Connect establishes WebRTC connection via WHIP protocol
func (w *WHIPClient) Connect(publishURL string, hasVideo, hasAudio bool) error {
	// Create WebRTC API with specific codecs
	w.logger.Info("  Configuring media engine...\n")
	m := &webrtc.MediaEngine{}

	// Register H.264 codec if video is available
	if hasVideo {
		if err := m.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType:    webrtc.MimeTypeH264,
				ClockRate:   90000,
				SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
			},
			PayloadType: 96,
		}, webrtc.RTPCodecTypeVideo); err != nil {
			return fmt.Errorf("failed to register H.264 codec: %w", err)
		}
		w.logger.Info("  ✓ H.264 codec registered (PT=96, 90kHz)\n")
	}

	// Register Opus codec if audio is available
	if hasAudio {
		if err := m.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType:    webrtc.MimeTypeOpus,
				ClockRate:   48000,
				Channels:    2,
				SDPFmtpLine: "minptime=10;useinbandfec=1;stereo=1;sprop-stereo=1",
			},
			PayloadType: 111,
		}, webrtc.RTPCodecTypeAudio); err != nil {
			return fmt.Errorf("failed to register Opus codec: %w", err)
		}
		w.logger.Info("  ✓ Opus codec registered (PT=111, 48kHz, stereo)\n")
	}

	api := webrtc.NewAPI(webrtc.WithMediaEngine(m))

	// Create peer connection
	w.logger.Info("  Creating peer connection...\n")
	config := webrtc.Configuration{
		ICEServers: []webrtc.ICEServer{},
	}

	// Add STUN servers from options
	for _, stunURL := range w.opts.STUNServers {
		config.ICEServers = append(config.ICEServers, webrtc.ICEServer{
			URLs: []string{stunURL},
		})
	}

	pc, err := api.NewPeerConnection(config)
	if err != nil {
		return fmt.Errorf("failed to create peer connection: %w", err)
	}
	w.peerConn = pc
	w.logger.Info("  ✓ Peer connection created\n")

	// Create and add video track
	if hasVideo {
		if err := w.createVideoTrack(pc); err != nil {
			return err
		}
	}

	// Create and add audio track
	if hasAudio {
		if err := w.createAudioTrack(pc); err != nil {
			return err
		}
	}

	// Set up connection state handlers
	w.setupConnectionHandlers(pc)

	// Create offer
	w.logger.Info("  Creating SDP offer...\n")
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return fmt.Errorf("failed to create offer: %w", err)
	}
	w.logger.Info("  ✓ SDP offer created\n")

	// Set local description
	w.logger.Info("  Setting local description...\n")
	if err = pc.SetLocalDescription(offer); err != nil {
		return fmt.Errorf("failed to set local description: %w", err)
	}
	w.logger.Info("  ✓ Local description set\n")

	// Wait for ICE gathering to complete
	w.logger.Info("  Waiting for ICE gathering...\n")
	gatherComplete := webrtc.GatheringCompletePromise(pc)
	<-gatherComplete
	w.logger.Info("  ✓ ICE gathering complete\n")

	// Send offer to WHIP endpoint
	w.logger.Info("  Sending WHIP request to Cloudflare...\n")

	offerSDP := pc.LocalDescription().SDP
	w.logger.Info("  Offer SDP length: %d bytes\n", len(offerSDP))

	req, err := http.NewRequest("POST", publishURL, bytes.NewBufferString(offerSDP))
	if err != nil {
		return fmt.Errorf("failed to create HTTP request: %w", err)
	}
	req.Header.Set("Content-Type", "application/sdp")

	client := &http.Client{Timeout: w.opts.Timeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("WHIP request failed: %w", err)
	}
	defer resp.Body.Close()

	w.logger.Info("  Response status: %d %s\n", resp.StatusCode, resp.Status)
	w.logger.Debug("  Response headers:\n")
	for k, v := range resp.Header {
		w.logger.Debug("    %s: %s\n", k, v)
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		// Read error body for debugging
		var errorBody bytes.Buffer
		errorBody.ReadFrom(resp.Body)
		return fmt.Errorf("WHIP server returned status %d: %s", resp.StatusCode, errorBody.String())
	}

	// Read answer SDP from response body
	w.logger.Info("  ✓ Received answer from Cloudflare (status=%d)\n", resp.StatusCode)

	// Save the resource URL for DELETE on shutdown
	locationHeader := resp.Header.Get("Location")
	if locationHeader != "" {
		// Construct full URL from relative Location header
		if locationHeader[0] == '/' {
			w.resourceURL = "https://customer-51r7ggqg830zbmef.cloudflarestream.com" + locationHeader
		} else {
			w.resourceURL = locationHeader
		}
		w.logger.Info("  Resource URL: %s\n", w.resourceURL)
	}

	var answerSDP bytes.Buffer
	if _, err := answerSDP.ReadFrom(resp.Body); err != nil {
		return fmt.Errorf("failed to read answer: %w", err)
	}

	answer := webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  answerSDP.String(),
	}

	w.logger.Debug("  Answer SDP length: %d bytes\n", len(answer.SDP))

	// Set remote description
	w.logger.Info("  Setting remote description...\n")
	if err = pc.SetRemoteDescription(answer); err != nil {
		return fmt.Errorf("failed to set remote description: %w", err)
	}
	w.logger.Info("  ✓ Remote description set\n")

	return nil
}

// createVideoTrack creates and adds a video track to the peer connection
func (w *WHIPClient) createVideoTrack(pc *webrtc.PeerConnection) error {
	w.logger.Info("  Creating video track...\n")
	videoTrack, err := webrtc.NewTrackLocalStaticRTP(
		webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeH264,
			ClockRate: 90000,
		},
		"video",
		"stream",
	)
	if err != nil {
		return fmt.Errorf("failed to create video track: %w", err)
	}

	rtpSender, err := pc.AddTrack(videoTrack)
	if err != nil {
		return fmt.Errorf("failed to add video track: %w", err)
	}
	w.videoTrack = videoTrack
	w.logger.Info("  ✓ Video track added (SSRC will be assigned)\n")

	// Handle RTCP packets
	go func() {
		rtcpBuf := make([]byte, 1500)
		for {
			if _, _, rtcpErr := rtpSender.Read(rtcpBuf); rtcpErr != nil {
				return
			}
		}
	}()

	return nil
}

// createAudioTrack creates and adds an audio track to the peer connection
func (w *WHIPClient) createAudioTrack(pc *webrtc.PeerConnection) error {
	w.logger.Info("  Creating audio track...\n")
	audioTrack, err := webrtc.NewTrackLocalStaticRTP(
		webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeOpus,
			ClockRate: 48000,
			Channels:  2,
		},
		"audio",
		"stream",
	)
	if err != nil {
		return fmt.Errorf("failed to create audio track: %w", err)
	}

	rtpSender, err := pc.AddTrack(audioTrack)
	if err != nil {
		return fmt.Errorf("failed to add audio track: %w", err)
	}
	w.audioTrack = audioTrack
	w.logger.Info("  ✓ Audio track added\n")

	// Handle RTCP packets
	go func() {
		rtcpBuf := make([]byte, 1500)
		for {
			if _, _, rtcpErr := rtpSender.Read(rtcpBuf); rtcpErr != nil {
				return
			}
		}
	}()

	return nil
}

// setupConnectionHandlers sets up WebRTC connection state handlers
func (w *WHIPClient) setupConnectionHandlers(pc *webrtc.PeerConnection) {
	// Set up connection state handler
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		w.logger.Info("  [WebRTC] Connection state changed: %s\n", state.String())

		if state == webrtc.PeerConnectionStateFailed {
			w.logger.Error("  ERROR: WebRTC connection failed!\n")
		} else if state == webrtc.PeerConnectionStateConnected {
			w.logger.Info("  ✓ WebRTC connection established!\n")
		}
	})

	// Set up ICE connection state handler
	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		w.logger.Debug("  [ICE] Connection state: %s\n", state.String())
	})

	// Set up ICE candidate handler
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate != nil {
			w.logger.Debug("  [ICE] New candidate: %s\n", candidate.String())
		} else {
			w.logger.Debug("  [ICE] Candidate gathering complete\n")
		}
	})
}

// SendMedia sends a media unit to the WebRTC connection
func (w *WHIPClient) SendMedia(unit *MediaUnit) error {
	// Get appropriate track
	var track *webrtc.TrackLocalStaticRTP
	if unit.IsVideo {
		track = w.videoTrack
	} else {
		track = w.audioTrack
	}

	if track != nil {
		for _, pkt := range unit.RTPPackets {
			// Write RTP packet to WebRTC track
			if err := track.WriteRTP(pkt); err != nil {
				w.logger.Error("ERROR: Failed to write RTP to %s track: %v\n",
					map[bool]string{true: "video", false: "audio"}[unit.IsVideo], err)
				return fmt.Errorf("failed to write RTP to %s track: %w",
					map[bool]string{true: "video", false: "audio"}[unit.IsVideo], err)
			}
		}
	}

	return nil
}

// Close closes the WHIP connection and sends DELETE to resource URL
func (w *WHIPClient) Close() error {
	// Send DELETE to WHIP resource (proper WHIP termination per IETF draft)
	if w.resourceURL != "" {
		w.logger.Info("  Terminating WHIP session...\n")

		req, err := http.NewRequest("DELETE", w.resourceURL, nil)
		if err != nil {
			w.logger.Warn("  ⚠ Failed to create DELETE request: %v\n", err)
		} else {
			client := &http.Client{Timeout: 5 * time.Second}
			resp, err := client.Do(req)
			if err != nil {
				w.logger.Warn("  ⚠ WHIP DELETE request failed: %v\n", err)
			} else {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
					w.logger.Info("  ✓ WHIP session terminated successfully (status=%d)\n", resp.StatusCode)
				} else {
					w.logger.Warn("  ⚠ WHIP DELETE returned status=%d (may already be closed)\n", resp.StatusCode)
				}
			}
		}
	} else {
		w.logger.Warn("  ⚠ No WHIP resource URL to delete\n")
	}

	// Close WebRTC peer connection
	if w.peerConn != nil {
		w.logger.Info("  Closing WebRTC peer connection...\n")
		if err := w.peerConn.Close(); err != nil {
			w.logger.Warn("  ⚠ Failed to close peer connection: %v\n", err)
			return err
		}
		w.logger.Info("  ✓ WebRTC peer connection closed\n")
	}

	return nil
}


package main

import (
	"os"
	"time"
)

// Config holds the main configuration for the pipeline
type Config struct {
	RTSPSourceURL     string
	WHIPPublishURL    string
	PayloadMaxSize    int
	ChannelBufferSize int
	Logger            Logger
}

// RTSPOptions configures RTSP client behavior
type RTSPOptions struct {
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	Logger       Logger
}

// WHIPOptions configures WebRTC/WHIP client behavior
type WHIPOptions struct {
	Timeout     time.Duration
	STUNServers []string
	Logger      Logger
}

// H264Options configures H.264 video processing
type H264Options struct {
	PayloadMaxSize int
	Logger         Logger
}

// OpusOptions configures Opus audio processing
type OpusOptions struct {
	Logger Logger
}

// DefaultConfig returns a configuration with sensible defaults
func DefaultConfig(logger Logger) Config {
	if logger == nil {
		logger = NewLogger(true)
	}
	
	// Read URLs from environment variables
	rtspSourceURL := os.Getenv("RTSP_SOURCE_URL")
	whipPublishURL := os.Getenv("WHIP_PUBLISH_URL")

	if rtspSourceURL == "" {
		logger.Error("RTSP_SOURCE_URL is not set")
		os.Exit(1)
	}
	if whipPublishURL == "" {
		logger.Error("WHIP_PUBLISH_URL is not set")
		os.Exit(1)
	}
	
	
	return Config{
		RTSPSourceURL:     rtspSourceURL,
		WHIPPublishURL:    whipPublishURL,
		PayloadMaxSize:    1188, // 1200 - 12 byte RTP header
		ChannelBufferSize: 512,
		Logger:            logger,
	}
}

// DefaultRTSPOptions returns RTSP options with sensible defaults
func DefaultRTSPOptions(logger Logger) RTSPOptions {
	if logger == nil {
		logger = NewLogger(true)
	}
	return RTSPOptions{
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		Logger:       logger,
	}
}

// DefaultWHIPOptions returns WHIP options with sensible defaults
func DefaultWHIPOptions(logger Logger) WHIPOptions {
	if logger == nil {
		logger = NewLogger(true)
	}
	return WHIPOptions{
		Timeout:     10 * time.Second,
		STUNServers: []string{"stun:stun.l.google.com:19302"},
		Logger:      logger,
	}
}

// DefaultH264Options returns H.264 options with sensible defaults
func DefaultH264Options(payloadMaxSize int, logger Logger) H264Options {
	if logger == nil {
		logger = NewLogger(true)
	}
	return H264Options{
		PayloadMaxSize: payloadMaxSize,
		Logger:         logger,
	}
}

// DefaultOpusOptions returns Opus options with sensible defaults
func DefaultOpusOptions(logger Logger) OpusOptions {
	if logger == nil {
		logger = NewLogger(true)
	}
	return OpusOptions{
		Logger: logger,
	}
}


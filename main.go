package main

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/base"
)

func main() {
	// Create logger (can be toggled with LOG_ENABLED environment variable)
	logEnabled := os.Getenv("LOG_ENABLED")
	logger := NewLogger(logEnabled != "false")

	logger.Println("=== RTSP to WHIP Publisher ===")

	// Load configuration
	config := loadConfig(logger)
	
	// Mask credentials in output for security
	displayURL := maskCredentials(config.RTSPSourceURL)
	logger.Print("RTSP Source: %s\n", displayURL)
	logger.Print("WHIP Target: %s\n\n", config.WHIPPublishURL)

	// Create pipeline
	pipeline := NewPipeline(config)

	// Set up signal handling for graceful shutdown
	sigChan := setupSignalHandler(pipeline)
	
	var shutdownWg sync.WaitGroup
	shutdownWg.Add(1)
	
	go func() {
		defer shutdownWg.Done()
		sig := <-sigChan
		logger.Print("\n\n🛑 Received signal: %v\n", sig)
		logger.Println("Initiating graceful shutdown...")
		pipeline.Shutdown()
	}()

	// Start the pipeline
	if err := pipeline.Start(); err != nil {
		logger.Error("ERROR: Failed to start pipeline: %v\n", err)
		panic(err)
	}

	// Run RTSP reception in a goroutine so we can listen for shutdown signal
	rtspDone := make(chan error, 1)
	go func() {
		rtspDone <- pipeline.ReceiveRTSP()
	}()
	
	// Wait for either RTSP to end or shutdown signal
	select {
	case err := <-rtspDone:
		if err != nil && pipeline.Context().Err() == nil {
			logger.Error("ERROR: RTSP reception failed: %v\n", err)
			pipeline.Shutdown()
			panic(err)
		}
		logger.Println("\n✓ RTSP reception ended")
		pipeline.Shutdown()
		
	case <-pipeline.Context().Done():
		// Shutdown initiated by signal
		// Wait for RTSP to stop
		pipeline.WaitForShutdown(rtspDone, 2*time.Second)
		
		// Wait for shutdown goroutine to complete (includes WHIP DELETE)
		shutdownWg.Wait()
	}
	
	logger.Println("\n👋 Goodbye!")
}

// loadConfig loads configuration from environment variables or defaults
func loadConfig(logger Logger) Config {
	config := DefaultConfig(logger)

	// Allow RTSP URL override via environment variable
	if sourceURL := os.Getenv("RTSP_URL"); sourceURL != "" {
		config.RTSPSourceURL = sourceURL
	}

	// Allow WHIP URL override via environment variable
	if whipURL := os.Getenv("WHIP_URL"); whipURL != "" {
		config.WHIPPublishURL = whipURL
	}

	return config
}

// setupSignalHandler sets up OS signal handling for graceful shutdown
func setupSignalHandler(pipeline *Pipeline) chan os.Signal {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	return sigChan
}

// maskCredentials masks credentials in URL for security
func maskCredentials(sourceURL string) string {
	u, err := base.ParseURL(sourceURL)
	if err != nil {
		return sourceURL
	}

	if u.User != nil {
		displayURL := u.Scheme + "://" + u.User.Username() + ":***@" + u.Host + u.Path
		if u.RawQuery != "" {
			displayURL += "?" + u.RawQuery
		}
		return displayURL
	}

	return sourceURL
}

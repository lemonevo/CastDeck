package protocol

import (
	"context"
	"net/http"
)

// Protocol defines a casting protocol receiver (DLNA, Bilibili NVA, AirPlay, etc.).
type Protocol interface {
	Name() string
	Start(ctx context.Context) error
	Stop() error
}

// HTTPProtocol is implemented by protocols that expose HTTP/SOAP endpoints.
type HTTPProtocol interface {
	Protocol
	RegisterRoutes(mux *http.ServeMux)
}

// CompanionProtocol can run in parallel alongside the primary protocol (e.g. AirPlay).
type CompanionProtocol interface {
	Protocol
	SupportsParallel() bool
}

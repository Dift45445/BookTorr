// Package discovery implements local-network discovery of BookTorr servers.
//
// Servers that explicitly run in LAN host mode listen on a fixed UDP port and
// answer small JSON probes with their HTTP port and display name. Clients send
// probes to broadcast addresses of every IPv4 interface they have.
package discovery

const (
	// App identifies BookTorr packets on the shared discovery port.
	App = "booktorr"
	// Protocol is the discovery wire protocol version.
	Protocol = 1
	// DefaultPort is the UDP port used for probes and replies.
	DefaultPort = 8097

	TypeProbe  = "probe"
	TypeServer = "server"

	maxPacketSize = 2048
)

type probePacket struct {
	App      string `json:"app"`
	Protocol int    `json:"protocol"`
	Type     string `json:"type"`
	Nonce    string `json:"nonce"`
}

type serverPacket struct {
	App          string `json:"app"`
	Protocol     int    `json:"protocol"`
	Type         string `json:"type"`
	Nonce        string `json:"nonce,omitempty"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Port         int    `json:"port"`
	AuthRequired bool   `json:"auth_required"`
	Version      string `json:"version,omitempty"`
	Platform     string `json:"platform,omitempty"`
}

// Info is the information a server advertises on the LAN.
type Info struct {
	ID           string
	Name         string
	Port         int
	AuthRequired bool
	Version      string
	Platform     string
}

// Server is a discovered BookTorr server as returned by Scan and the REST API.
type Server struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	URL          string `json:"url"`
	AuthRequired bool   `json:"auth_required"`
	Version      string `json:"version,omitempty"`
	Platform     string `json:"platform,omitempty"`
}

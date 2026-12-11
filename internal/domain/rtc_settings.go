package domain

type RTCSettings struct {
	Enabled    bool
	ICEServers []ICEServer
	Interface  string
}

type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

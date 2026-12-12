package sdcp

type Attributes struct {
	Name                string   `json:"Name"`
	MachineName         string   `json:"MachineName"`
	BrandName           string   `json:"BrandName"`
	ProtocolVersion     string   `json:"ProtocolVersion"`
	FirmwareVersion     string   `json:"FirmwareVersion"`
	MainboardID         string   `json:"MainboardID"`
	MainboardAddress    string   `json:"MainboardIP"`
	NetworkStatus       string   `json:"NetworkStatus"`
	Capabilities        []string `json:"Capabilities"`
	FileTypes           []string `json:"SupportFileType"`
	RemainingBytes      int64    `json:"RemainingMemory"`
	CameraConnected     Flag     `json:"CameraStatus"`
	USBDiskConnected    Flag     `json:"UsbDiskStatus"`
	VideoStreams        int      `json:"NumberOfVideoStreamConnected"`
	MaximumVideoStreams int      `json:"MaximumVideoStreamAllowed"`
}

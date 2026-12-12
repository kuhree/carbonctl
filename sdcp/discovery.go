package sdcp

import (
	"encoding/json"
	"errors"
)

const (
	DiscoveryPort  = 3000
	WebsocketPort  = 3030
	WebsocketPath  = "/websocket"
	DiscoveryProbe = "M99999"
)

type Discovery struct {
	Name            string `json:"Name"`
	MachineName     string `json:"MachineName"`
	BrandName       string `json:"BrandName"`
	MainboardID     string `json:"MainboardID"`
	Address         string `json:"MainboardIP"`
	ProtocolVersion string `json:"ProtocolVersion"`
	FirmwareVersion string `json:"FirmwareVersion"`
}

func DecodeDiscovery(datagram []byte) (Discovery, error) {
	var envelope struct {
		Data Discovery `json:"Data"`
	}
	if err := json.Unmarshal(datagram, &envelope); err != nil {
		return Discovery{}, err
	}
	if envelope.Data.MainboardID == "" {
		return Discovery{}, errors.New("sdcp: discovery answer has no mainboard identity")
	}
	return envelope.Data, nil
}

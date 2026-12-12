// Package sdcp is the Smart Device Control Protocol as the Elegoo Centauri
// Carbon speaks it: the requests a client may send and the messages the
// printer sends back. It does no input or output.
package sdcp

type Command int

const (
	CommandStatus          Command = 0
	CommandAttributes      Command = 1
	CommandDisconnect      Command = 64
	CommandStartPrint      Command = 128
	CommandPausePrint      Command = 129
	CommandStopPrint       Command = 130
	CommandResumePrint     Command = 131
	CommandStopFeeding     Command = 132
	CommandSkipPreheating  Command = 133
	CommandPowerLossStatus Command = 134
	CommandPowerLossAction Command = 135
	CommandRenamePrinter   Command = 192
	CommandEndFileTransfer Command = 255
	CommandRenameFile      Command = 257
	CommandListFiles       Command = 258
	CommandDeleteFiles     Command = 259
	CommandFileDetails     Command = 260
	CommandListHistory     Command = 320
	CommandTaskDetails     Command = 321
	CommandDeleteHistory   Command = 322
	CommandHistoryVideo    Command = 323
	CommandMaterials       Command = 324
	CommandVideoStream     Command = 386
	CommandTimeLapse       Command = 387
	CommandMoveAxis        Command = 401
	CommandHomeAxis        Command = 402
	CommandSetStatus       Command = 403
	CommandFileColors      Command = 503
)

var commandNames = map[Command]string{
	CommandStatus:          "status",
	CommandAttributes:      "attributes",
	CommandDisconnect:      "disconnect",
	CommandStartPrint:      "start-print",
	CommandPausePrint:      "pause-print",
	CommandStopPrint:       "stop-print",
	CommandResumePrint:     "resume-print",
	CommandStopFeeding:     "stop-feeding",
	CommandSkipPreheating:  "skip-preheating",
	CommandPowerLossStatus: "power-loss-status",
	CommandPowerLossAction: "power-loss-action",
	CommandRenamePrinter:   "rename-printer",
	CommandEndFileTransfer: "end-file-transfer",
	CommandRenameFile:      "rename-file",
	CommandListFiles:       "list-files",
	CommandDeleteFiles:     "delete-files",
	CommandFileDetails:     "file-details",
	CommandListHistory:     "list-history",
	CommandTaskDetails:     "task-details",
	CommandDeleteHistory:   "delete-history",
	CommandHistoryVideo:    "history-video",
	CommandMaterials:       "materials",
	CommandVideoStream:     "video-stream",
	CommandTimeLapse:       "time-lapse",
	CommandMoveAxis:        "move-axis",
	CommandHomeAxis:        "home-axis",
	CommandSetStatus:       "set-status",
	CommandFileColors:      "file-colors",
}

func (command Command) Name() string {
	if name, ok := commandNames[command]; ok {
		return name
	}
	return "unknown"
}

func (command Command) Known() bool {
	_, ok := commandNames[command]
	return ok
}

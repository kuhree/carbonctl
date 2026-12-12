package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"

	"git.kuhree.com/kuhree.com/carbonctl/store"
)

// StreamHeartbeatInterval is how long the event stream stays silent before
// it sends a comment, so a proxy does not take a quiet printer for a dead
// connection.
const StreamHeartbeatInterval = 15 * time.Second

type streamInput struct {
	After       int64 `query:"after" minimum:"0" doc:"First send the stored records with a sequence above this. 0 sends none of the past."`
	LastEventID int64 `header:"Last-Event-ID" doc:"What a browser sends when it reconnects: the sequence of the last record it got."`
}

func (api *API) registerStream() {
	sse.Register(api.huma, huma.Operation{
		OperationID: "stream_events", Method: http.MethodGet, Path: "/events/stream", Tags: []string{"reading"},
		Summary:     "Follow the printer as it changes (server-sent events)",
		Description: "Sends a status event now and after every status the printer sends, and a record event for each event carbonctl stores, with its sequence as the event's id. A client that falls too far behind is disconnected and reconnects with the last id it got.",
	}, map[string]any{"status": Status{}, "record": store.Record{}}, api.stream)
}

func (api *API) stream(ctx context.Context, input *streamInput, send sse.Sender) {
	updates, cancel := api.config.Source.Subscribe()
	defer cancel()
	last := max(input.After, input.LastEventID)
	record := func(record store.Record) error {
		if record.Sequence <= last {
			return nil
		}
		last = record.Sequence
		return send(sse.Message{IDString: strconv.FormatInt(record.Sequence, 10), Data: record})
	}
	if last > 0 {
		missed, err := api.config.Source.Records(ctx, store.Query{After: last})
		if err != nil {
			return
		}
		for _, stored := range missed {
			if record(stored) != nil {
				return
			}
		}
	}
	if send(sse.Message{Data: statusOf(api.config.Source.State(), api.config.Now())}) != nil {
		return
	}
	heartbeat := time.NewTicker(StreamHeartbeatInterval)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if send(sse.Message{Comment: "the printer is quiet"}) != nil {
				return
			}
		case update, subscribed := <-updates:
			if !subscribed {
				return
			}
			for _, stored := range update.Records {
				if record(stored) != nil {
					return
				}
			}
			if send(sse.Message{Data: statusOf(update.State, api.config.Now())}) != nil {
				return
			}
			heartbeat.Reset(StreamHeartbeatInterval)
		}
	}
}

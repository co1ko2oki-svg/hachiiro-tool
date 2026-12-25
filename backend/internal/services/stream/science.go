package stream

import (
	"context"
	"time"

	"arychi-web/backend/internal/discord/rest"
)

// SendStreamScienceEvent dispatches Discord desktop-client analytics events to /api/v9/science,
// matching lawerth/discord-streamer's telemetry flow so streaming badge hours are tracked.
func SendStreamScienceEvent(
	ctx context.Context,
	rc *rest.Client,
	eventType string,
	guildID string,
	channelID string,
	mediaSessionID string,
	streamKey string,
) {
	if rc == nil || eventType == "" {
		return
	}
	props := map[string]any{
		"client_track_timestamp": time.Now().UnixMilli(),
		"guild_id":               guildID,
		"channel_id":             channelID,
		"channel_type":           2,
	}
	if mediaSessionID != "" {
		props["media_session_id"] = mediaSessionID
	}
	if streamKey != "" {
		props["stream_key"] = streamKey
	}

	_, _ = rc.Post(ctx, rest.DiscordAPIBaseV9+"/science", &rest.RequestOptions{
		Body: map[string]any{
			"events": []map[string]any{
				{
					"type":       eventType,
					"properties": props,
				},
			},
		},
	})
}

// StartStreamTelemetryLoop periodically emits video_stream_heartbeat events until ctx is cancelled.
func StartStreamTelemetryLoop(
	ctx context.Context,
	rc *rest.Client,
	guildID string,
	channelID string,
	mediaSessionID string,
	streamKey string,
) {
	if rc == nil {
		return
	}
	SendStreamScienceEvent(ctx, rc, "media_session_joined", guildID, channelID, mediaSessionID, streamKey)
	SendStreamScienceEvent(ctx, rc, "video_stream_started", guildID, channelID, mediaSessionID, streamKey)

	ticker := time.NewTicker(30 * time.Second)
	defer func() {
		ticker.Stop()
		endCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		SendStreamScienceEvent(endCtx, rc, "video_stream_ended", guildID, channelID, mediaSessionID, streamKey)
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			SendStreamScienceEvent(ctx, rc, "video_stream_heartbeat", guildID, channelID, mediaSessionID, streamKey)
		}
	}
}

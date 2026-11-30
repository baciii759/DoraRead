package main

import (
	"context"
	"errors"
	"runtime/debug"
	"time"
)

type preprocessingKey struct{}
type preprocessingLog struct{ Events []any }

func preprocessingContext(ctx context.Context) (context.Context, *preprocessingLog) {
	value := &preprocessingLog{}
	return context.WithValue(ctx, preprocessingKey{}, value), value
}
func recordPreprocessing(ctx context.Context, request, response any, started time.Time, err error) {
	if value, ok := ctx.Value(preprocessingKey{}).(*preprocessingLog); ok {
		event := map[string]any{"stage": "audio.transcription", "request": request, "response": response, "startedAt": started, "endedAt": time.Now().UTC()}
		if err != nil {
			var diagnostic *diagnosticError
			if errors.As(err, &diagnostic) {
				event["error"] = diagnostic.Details
			} else {
				event["error"] = err.Error()
			}
			event["stacktrace"] = string(debug.Stack())
		}
		value.Events = append(value.Events, event)
	}
}

package service

import "go.opentelemetry.io/otel/attribute"

type stringSet struct{ pairs []attribute.KeyValue }

func (set stringSet) Value(key string) (string, bool) {
	for _, pair := range set.pairs {
		if string(pair.Key) == key {
			return pair.Value.AsString(), true
		}
	}
	return "", false
}

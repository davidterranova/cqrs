package eventrepository

import (
	"fmt"
	"maps"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
)

type aggregateRef struct {
	aggregateType eventsourcing.AggregateType
	aggregateId   uuid.UUID
}

// uniqueValuesAfter returns the values held once events are saved, leaving the current ones untouched.
// It is called with the lock held.
func (r *inMemoryEventRepository) uniqueValuesAfter(events []eventsourcing.EventInternal) (map[eventsourcing.UniqueValue]aggregateRef, error) {
	held := maps.Clone(r.unique)
	for _, event := range events {
		owner := aggregateRef{aggregateType: event.AggregateType, aggregateId: event.AggregateId}
		for _, v := range event.Releases {
			if held[v] == owner {
				delete(held, v)
			}
		}
		for _, v := range event.Claims {
			if current, ok := held[v]; ok && current != owner {
				return nil, fmt.Errorf("%w: scope %q", eventsourcing.ErrUniqueValueTaken, v.Scope)
			}
			held[v] = owner
		}
	}

	return held, nil
}

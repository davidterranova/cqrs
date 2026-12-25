package eventrepository

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

type inMemoryEventRepository struct {
	// events are stored by aggregate id
	aggregateEvents map[uuid.UUID][]*eventsourcing.EventInternal
	// outbox for unpublished events
	outbox []*eventsourcing.EventInternal
	mtx    sync.RWMutex

	consumers  map[string]eventsourcing.AggregateType
	deliveries []*delivery
	// claimed holds the deliveries being handled
	claimed map[*delivery]bool
}

func NewInMemoryEventRepository() *inMemoryEventRepository {
	return &inMemoryEventRepository{
		aggregateEvents: make(map[uuid.UUID][]*eventsourcing.EventInternal),
		outbox:          make([]*eventsourcing.EventInternal, 0),
		consumers:       make(map[string]eventsourcing.AggregateType),
		claimed:         make(map[*delivery]bool),
	}
}

func (r *inMemoryEventRepository) Save(_ context.Context, publishOutbox bool, events ...eventsourcing.EventInternal) error {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	// checked before anything is stored: the batch is saved whole or not at all
	if err := r.checkVersions(events); err != nil {
		return err
	}

	for _, e := range events {
		e := e
		log.Debug().
			Str("event_id", e.EventId.String()).
			Str("event_type", string(e.EventType)).
			Str("aggregate_type", string(e.AggregateType)).
			Str("aggregate_id", e.AggregateId.String()).
			Msg("event repository: saving event")

		aggregateId := e.AggregateId
		aggregateEvents, ok := r.aggregateEvents[aggregateId]
		if !ok {
			aggregateEvents = make([]*eventsourcing.EventInternal, 0)
		}
		aggregateEvents = append(aggregateEvents, &e)
		r.aggregateEvents[aggregateId] = aggregateEvents

		// outbox
		r.outbox = append(r.outbox, &e)
		r.queueDeliveries(&e)
	}

	return nil
}

type versionKey struct {
	aggregateType eventsourcing.AggregateType
	aggregateId   uuid.UUID
	version       int
}

func versionKeyOf(e eventsourcing.EventInternal) versionKey {
	return versionKey{aggregateType: e.AggregateType, aggregateId: e.AggregateId, version: e.AggregateVersion}
}

// checkVersions refuses a version that is already stored, or present twice in events.
func (r *inMemoryEventRepository) checkVersions(events []eventsourcing.EventInternal) error {
	taken := make(map[versionKey]bool)
	for _, event := range events {
		for _, stored := range r.aggregateEvents[event.AggregateId] {
			taken[versionKeyOf(*stored)] = true
		}
	}

	for _, event := range events {
		key := versionKeyOf(event)
		if taken[key] {
			return fmt.Errorf("%w: %s %s already has version %d", eventsourcing.ErrVersionConflict, key.aggregateType, key.aggregateId, key.version)
		}
		taken[key] = true
	}

	return nil
}

func (r *inMemoryEventRepository) Get(_ context.Context, filter eventsourcing.EventQuery) ([]eventsourcing.EventInternal, error) {
	r.mtx.RLock()
	defer r.mtx.RUnlock()

	events := make([]eventsourcing.EventInternal, 0)
	for _, me := range r.outbox {
		if matches(filter, me) {
			events = append(events, *me)
		}
	}

	// the same order as the Postgres repository
	byAggregate := filter.AggregateId() != nil
	slices.SortStableFunc(events, func(a, b eventsourcing.EventInternal) int {
		if byAggregate {
			return cmp.Compare(a.AggregateVersion, b.AggregateVersion)
		}

		if order := a.EventIssuedAt.Compare(b.EventIssuedAt); order != 0 {
			return order
		}
		if order := bytes.Compare(a.AggregateId[:], b.AggregateId[:]); order != 0 {
			return order
		}

		return cmp.Compare(a.AggregateVersion, b.AggregateVersion)
	})

	if limit := filter.Limit(); limit != nil && len(events) > *limit {
		events = events[:*limit]
	}

	return events, nil
}

//nolint:cyclop
func matches(filter eventsourcing.EventQuery, e *eventsourcing.EventInternal) bool {
	switch {
	case filter.AggregateId() != nil && *filter.AggregateId() != e.AggregateId:
		return false
	case filter.AggregateType() != nil && *filter.AggregateType() != e.AggregateType:
		return false
	case filter.EventType() != nil && *filter.EventType() != e.EventType:
		return false
	case filter.Published() != nil && *filter.Published() != e.EventPublished:
		return false
	case filter.IssuedBy() != nil && filter.IssuedBy().String() != e.EventIssuedBy:
		return false
	case filter.AfterVersion() != nil && e.AggregateVersion <= *filter.AfterVersion():
		return false
	case filter.UpToVersion() != nil && e.AggregateVersion > *filter.UpToVersion():
		return false
	}

	return true
}

func (r *inMemoryEventRepository) GetUnpublished(_ context.Context, aggregateType eventsourcing.AggregateType, batchSize int) ([]eventsourcing.EventInternal, error) {
	r.mtx.RLock()
	defer r.mtx.RUnlock()

	unPublished := make([]eventsourcing.EventInternal, 0)
	for _, me := range r.outbox {
		if !me.EventPublished && me.AggregateType == aggregateType {
			unPublished = append(unPublished, *me)
		}
	}

	slices.SortStableFunc(unPublished, func(a, b eventsourcing.EventInternal) int {
		return cmp.Compare(a.AggregateVersion, b.AggregateVersion)
	})
	if len(unPublished) > batchSize {
		unPublished = unPublished[:batchSize]
	}

	for _, e := range unPublished {
		log.Debug().
			Str("event_type", string(e.EventType)).
			Str("event_id", e.EventId.String()).
			Str("aggregate_type", string(e.AggregateType)).
			Str("aggregate_id", e.AggregateId.String()).
			Msg("event repository: loading unpublished event")
	}

	return unPublished, nil
}

func (r *inMemoryEventRepository) MarkAs(_ context.Context, asPublished bool, events ...eventsourcing.EventInternal) error {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	log.Debug().
		Int("nb_events", len(events)).
		Bool("published", asPublished).
		Msg("marking events as")
	for _, e := range events {
		for _, me := range r.outbox {
			if me.EventId == e.EventId {
				log.Debug().
					Str("event_id", me.EventId.String()).
					Str("event_type", string(me.EventType)).
					Str("aggregate_type", string(me.AggregateType)).
					Bool("published", asPublished).
					Msg("event repository: marking event as")
				me.EventPublished = asPublished
			}
		}
	}

	return nil
}

package events

import (
	"sync"
	"time"
)

// IncidentLinks associates explicit transitions, never guesses root cause.
// Only the current process owns open associations. Historical records do not
// establish fresh health after a restart. No new probes or network actions.
const IncidentLinkCapacity = 256

type incidentLink struct {
	id string
	at time.Time
}
type IncidentLinks struct {
	mu           sync.Mutex
	open         map[string]incidentLink
	transactions map[string]incidentLink
	overflow     bool
}

func NewIncidentLinks() *IncidentLinks {
	return &IncidentLinks{open: map[string]incidentLink{}, transactions: map[string]incidentLink{}}
}

// ActiveID returns only the current process's live association.
func (l *IncidentLinks) ActiveID(family, component, object string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open[family+"\x00"+component+"\x00"+object].id
}
func (l *IncidentLinks) Overflow() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.overflow }
func (l *IncidentLinks) Link(e Event) Event {
	if e.IncidentID != "" || len(e.Component) > 64 || len(e.ObjectID) > 256 || e.Time.IsZero() {
		return e
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var family string
	var closing bool
	switch e.Type {
	case "module.health.down", "module.health.escalated", "module.health.recovered":
		family = "module"
		closing = e.Type == "module.health.recovered"
	case "device.network.down", "device.network.missing", "device.network.recovered":
		family = "network"
		closing = e.Type == "device.network.recovered"
	case "device.watchdog.failed", "device.watchdog.recovered":
		family = "watchdog"
		closing = e.Type == "device.watchdog.recovered"
	case "service.action.failed", "service.action.committed", "service.action.rejected", "transaction.committed", "transaction.failed", "transaction.ambiguous", "transaction.rolled_back":
		// An administrative action's outcome is not proof of service health.
		if e.TransactionID == "" || len(e.TransactionID) > 256 {
			return e
		}
		k := e.TransactionID
		if v, ok := l.transactions[k]; ok {
			e.IncidentID = v.id
			return e
		}
		if len(l.transactions) >= IncidentLinkCapacity {
			var oldest string
			var at time.Time
			for key, v := range l.transactions {
				if oldest == "" || v.at.Before(at) {
					oldest = key
					at = v.at
				}
			}
			delete(l.transactions, oldest)
		}
		id, err := NewEventID()
		if err != nil {
			l.overflow = true
			return e
		}
		l.transactions[k] = incidentLink{id, e.Time}
		e.IncidentID = id
		return e
	default:
		return e
	}
	if e.ObjectID == "" {
		return e
	}
	key := family + "\x00" + e.Component + "\x00" + e.ObjectID
	if v, ok := l.open[key]; ok {
		if e.Time.Before(v.at) {
			return e
		}
		e.IncidentID = v.id
		if closing {
			delete(l.open, key)
		}
		return e
	}
	if closing {
		return e
	}
	if len(l.open) >= IncidentLinkCapacity {
		l.overflow = true
		return e
	}
	id, err := NewEventID()
	if err != nil {
		l.overflow = true
		return e
	}
	l.open[key] = incidentLink{id, e.Time}
	e.IncidentID = id
	return e
}

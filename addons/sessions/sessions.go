package sessions

import (
	"crypto/rand"
	"encoding/base64"
	"time"

	"github.com/bernardoforcillo/amaro/addons/cache"
)

// Session is one user's session, holding data of type T. [Start] puts a
// *Session[T] in the request context and saves it after the handler returns;
// retrieve it with [Get].
//
// A Session is not safe for concurrent use: two simultaneous requests from
// the same browser each get their own copy, and the last one to finish wins.
type Session[T any] struct {
	// ID is the session identifier sent to the browser in the session
	// cookie and used as the cache key. It is 44 characters of
	// base64url-encoded crypto/rand output. Treat it as a secret: anyone
	// who has it can use the session.
	ID string
	// Data is the session's payload, the zero value of T for a new
	// session. Modify it during the request; Start saves it when the
	// handler returns. Note that cache.MemoryCache stores values by
	// reference, so when T is a map or contains pointers, other requests
	// for the same session see changes before they are saved.
	Data  T
	store Store[T]
	isNew bool
}

// Get returns the value stored under key when T is map[string]interface{}
// (as with sessions created by a [New] manager). It returns nil when the key
// is absent, the map is nil, or T is any other type.
func (s *Session[T]) Get(key string) interface{} {
	if any(s.Data) == nil {
		return nil
	}
	if m, ok := any(s.Data).(map[string]interface{}); ok {
		return m[key]
	}
	return nil
}

// Set stores value under key when T is map[string]interface{}, allocating
// the map first if Data is a nil map. It also works when T is an interface
// type that a map[string]interface{} satisfies (such as any) and Data is
// nil. For any other T, such as a struct, Set silently does nothing: assign
// to s.Data's fields instead. Set does not save the session.
func (s *Session[T]) Set(key string, value interface{}) {
	var m map[string]interface{}

	// Check if T is map[string]interface{}
	if existing, ok := any(s.Data).(map[string]interface{}); ok {
		if existing == nil {
			m = make(map[string]interface{})
		} else {
			m = existing
		}
	} else if any(s.Data) == nil {
		// T is likely interface{} or map (but nil value).
		// Try to create map and see if it fits T.
		m = make(map[string]interface{})
		if _, ok := any(m).(T); !ok {
			return // T doesn't support map
		}
	} else {
		return // T is likely a struct (not a map)
	}

	m[key] = value
	s.Data = any(m).(T)
}

// Save writes the session to the store that created it, which also restarts
// its TTL. [Start] calls it automatically after the handler; call it
// yourself only to persist changes earlier, for example before a long
// operation. It panics if the session was not created by a store (such as a
// Session literal).
func (s *Session[T]) Save() error {
	return s.store.Save(s)
}

// Store is the backend contract [Start] uses to load, create and persist
// sessions of type T; [Manager] implements it on top of a cache.Cache.
//
// Get returns the session with the given ID, or a new session (with a new
// ID) when there is none; a non-nil error makes Start fall back to
// NewSession. Save persists a session under its ID. Delete removes the
// session with the given ID. NewSession returns a fresh session with an
// unguessable ID that is not yet saved. CookieConfig returns the session
// cookie's name and the session lifetime. Implementations must be safe for
// concurrent use.
type Store[T any] interface {
	Get(id string) (*Session[T], error)
	Save(session *Session[T]) error
	Delete(id string) error
	NewSession() *Session[T]
	CookieConfig() (name string, ttl time.Duration)
}

// Provider is the parameter type of [Start]. It has exactly the methods of
// [Store], so any Store, including *[Manager], is a Provider.
type Provider[T any] interface {
	Store[T]
}

// Manager is the cache-backed [Store] for sessions holding data of type T.
// Session data is stored in the cache under the bare session ID (no prefix),
// with the manager's TTL, so share a cache with other features only if their
// keys cannot collide with 44-character IDs. A Manager is safe for
// concurrent use when its cache is. Create one with [NewManager] or [New].
type Manager[T any] struct {
	cookieName string
	ttl        time.Duration
	// Backend cache is now ANY type
	cache cache.Cache
}

// New returns a [Manager] whose sessions hold a map[string]interface{}, read
// and written with [Session.Get] and [Session.Set]. It is shorthand for
// NewManager[map[string]interface{}](cache, cookieName, ttl); prefer
// [NewManager] with a struct type when the session's shape is known.
func New(cache cache.Cache, cookieName string, ttl time.Duration) *Manager[map[string]interface{}] {
	return NewManager[map[string]interface{}](cache, cookieName, ttl)
}

// NewManager returns a [Manager] for sessions holding data of type T, stored
// in cache. cookieName names the cookie that carries the session ID, and ttl
// is both how long an unused session stays in the cache and the lifetime of
// the cookie; each request that goes through [Start] renews both. A ttl of
// zero or less stores sessions without expiry but makes the cookie already
// expired, so use a positive ttl.
func NewManager[T any](cache cache.Cache, cookieName string, ttl time.Duration) *Manager[T] {
	return &Manager[T]{
		cache:      cache,
		cookieName: cookieName,
		ttl:        ttl,
	}
}

// CookieConfig returns the session cookie's name and the session TTL given to
// [NewManager].
func (m *Manager[T]) CookieConfig() (string, time.Duration) {
	return m.cookieName, m.ttl
}

// Get returns the session stored in the cache under id. When there is none
// (including an empty, expired or forged id) or the cached value is not a T,
// it returns a new, unsaved session from [Manager.NewSession] with a fresh
// ID rather than an error, so a client-supplied ID is never adopted. The
// error is always nil.
func (m *Manager[T]) Get(id string) (*Session[T], error) {
	val, ok := m.cache.Get(id)
	if !ok {
		return m.NewSession(), nil
	}

	// Assert that retrieved value is T
	data, ok := val.(T)
	if !ok {
		// If type mismatch in cache, treat as new session (safe fallback)
		return m.NewSession(), nil
	}

	return &Session[T]{
		ID:    id,
		Data:  data,
		store: m,
		isNew: false,
	}, nil
}

// Save stores s.Data in the cache under s.ID with the manager's TTL,
// replacing any previous value and restarting the TTL. The error is always
// nil.
func (m *Manager[T]) Save(s *Session[T]) error {
	// Cache accepts interface{}, so we pass T directly
	m.cache.Set(s.ID, s.Data, m.ttl)
	return nil
}

// Delete removes the session with the given ID from the cache, for example
// on logout; later requests carrying that ID get a new session. The error is
// always nil.
//
// Within a request that went through [Start], the middleware saves the
// request's session again under the same ID after the handler returns,
// which undoes the deletion; to log out from such a handler, reset the
// session's Data to the zero value instead.
func (m *Manager[T]) Delete(id string) error {
	m.cache.Delete(id)
	return nil
}

// NewSession returns a new, unsaved session holding the zero value of T. Its
// ID is 32 bytes read from crypto/rand, base64url-encoded with padding (44
// characters), so it cannot be guessed.
func (m *Manager[T]) NewSession() *Session[T] {
	var data T
	return &Session[T]{
		ID:    base64.URLEncoding.EncodeToString(generateRandomBytes(32)),
		Data:  data,
		store: m,
		isNew: true,
	}
}

func generateRandomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

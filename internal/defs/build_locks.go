/*
 * Copyright 2022 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package defs

import "sync"

// BuildLocks serializes first use of the same key. Unlike a global lock it
// allows an initializer to use a different, not-yet-compiled type. Callers
// must check their cache again after acquiring the lock. The zero value
// is ready to use. Initializers must not depend cyclically on themselves.
type BuildLocks[K comparable] struct {
	mu     sync.Mutex
	active map[K]*buildLock
}

type buildLock struct {
	mu    sync.Mutex
	users int
}

func (l *BuildLocks[K]) Lock(key K) {
	l.mu.Lock()
	e := l.active[key]
	if e == nil {
		if l.active == nil {
			l.active = make(map[K]*buildLock)
		}
		e = new(buildLock)
		l.active[key] = e
	}
	e.users++ // includes waiters, so the entry outlives the last unlock
	l.mu.Unlock()
	e.mu.Lock()
}

func (l *BuildLocks[K]) Unlock(key K) {
	l.mu.Lock()
	e := l.active[key]
	e.mu.Unlock()
	e.users--
	if e.users == 0 {
		delete(l.active, key)
	}
	l.mu.Unlock()
}

// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build js

package control

// eventLogSupported is false in the browser: there is no file to stream the
// event log to, and the results are sent once, at the end (see results).
// LogEvent is then a no-op.
const eventLogSupported = false

// The input watch is never started in the browser (see eventLogSupported).
func startInputWatch(*eventStream) error { return nil }
func detachInputWatch(*eventStream)      {}
func removeInputWatch()                  {}

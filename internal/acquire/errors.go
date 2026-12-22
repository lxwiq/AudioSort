package acquire

import "errors"

// ErrNotFound is returned (wrapped) by clients when the remote has no such item.
var ErrNotFound = errors.New("not found")

// ErrBusy is returned (wrapped) by OpenState when another run holds the state.
var ErrBusy = errors.New("another audiosort run is in progress")

package domain

import "errors"

var (
	ErrNotFound          = errors.New("knowledge document not found")
	ErrAlreadyExists     = errors.New("knowledge document already exists")
	ErrInvalidArgument   = errors.New("invalid knowledge document argument")
	ErrFailedPrecondition = errors.New("knowledge document precondition failed")
	ErrInvalidTransition = errors.New("invalid knowledge document status transition")
)

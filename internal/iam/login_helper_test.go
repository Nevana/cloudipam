package iam

import (
	"context"

	"github.com/Nevana/cloudipam/internal/domain"
)

// LoginLocal signs in without a second factor; it refuses users who have one.
func (s *Service) LoginLocal(ctx context.Context, in domain.LoginRequest, clientIP string, perIP bool) (string, *domain.User, error) {
	res, err := s.Login(ctx, in, clientIP, perIP)
	if err != nil {
		return "", nil, err
	}
	if res.Challenge != "" {
		return "", nil, domain.Errorf(domain.CodeUnauthenticated, "this account needs a second factor")
	}
	return res.Token, res.User, nil
}

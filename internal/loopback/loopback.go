// Package loopback은 평문 http를 허용할 주소인지 가린다.
package loopback

import "net/netip"

// Is는 host가 이 기계 안의 주소인지 본다. 이름은 localhost만 인정한다.
func Is(host string) bool {
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

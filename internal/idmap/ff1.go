package idmap

import (
	"crypto/cipher"
	"encoding/binary"
	"math/big"
	"slices"
)

const ff1Rounds = 10

// ff1 encrypts or decrypts the numeral string x with format-preserving mode FF1
// of NIST SP 800-38G, revision 1: the result has the same length and radix.
// The variable names follow the standard. x must have at least two digits.
func ff1(block cipher.Block, x []byte, radix int, tweak []byte, decrypt bool) []byte {
	n := len(x)
	u := n / 2
	v := n - u
	a, b := slices.Clone(x[:u]), slices.Clone(x[u:])
	r := big.NewInt(int64(radix))
	modU := new(big.Int).Exp(r, big.NewInt(int64(u)), nil)
	modV := new(big.Int).Exp(r, big.NewInt(int64(v)), nil)
	size := (new(big.Int).Sub(modV, big.NewInt(1)).BitLen() + 7) / 8 // b in the standard
	d := 4*((size+3)/4) + 4

	// P || Q, with room for the round number and the numeral value at the end of Q.
	pad := (16 - (len(tweak)+size+1)%16) % 16
	pq := make([]byte, 16+len(tweak)+pad+1+size)
	copy(pq, []byte{1, 2, 1, byte(radix >> 16), byte(radix >> 8), byte(radix), ff1Rounds, byte(u)})
	binary.BigEndian.PutUint32(pq[8:], uint32(n))
	binary.BigEndian.PutUint32(pq[12:], uint32(len(tweak)))
	copy(pq[16:], tweak)
	round, value := len(pq)-size-1, pq[len(pq)-size:]

	s := make([]byte, (d+15)/16*16)
	y, c := new(big.Int), new(big.Int)
	for k := range ff1Rounds {
		i, input := k, b
		if decrypt {
			i, input = ff1Rounds-1-k, a
		}
		pq[round] = byte(i)
		numeral(c, input, r).FillBytes(value)
		clear(s[:16])
		for p := 0; p < len(pq); p += 16 {
			for j := range 16 {
				s[j] ^= pq[p+j]
			}
			block.Encrypt(s, s[:16])
		}
		for j := 1; j*16 < d; j++ {
			next := s[j*16 : j*16+16]
			copy(next, s[:16])
			binary.BigEndian.PutUint32(next[12:], binary.BigEndian.Uint32(next[12:])^uint32(j))
			block.Encrypt(next, next)
		}
		y.SetBytes(s[:d])
		m, mod := u, modU
		if i%2 == 1 {
			m, mod = v, modV
		}
		if decrypt {
			numeral(c, b, r)
			b, a = a, digits(c.Sub(c, y).Mod(c, mod), r, m)
		} else {
			numeral(c, a, r)
			a, b = b, digits(c.Add(c, y).Mod(c, mod), r, m)
		}
	}
	return append(a, b...)
}

func numeral(out *big.Int, x []byte, radix *big.Int) *big.Int {
	out.SetInt64(0)
	var d big.Int
	for _, v := range x {
		out.Add(out.Mul(out, radix), d.SetInt64(int64(v)))
	}
	return out
}

func digits(n, radix *big.Int, length int) []byte {
	out := make([]byte, length)
	var d big.Int
	for i := length - 1; i >= 0; i-- {
		n.DivMod(n, radix, &d)
		out[i] = byte(d.Int64())
	}
	return out
}

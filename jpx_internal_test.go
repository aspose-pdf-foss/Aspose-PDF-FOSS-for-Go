// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"
	"time"
)

// Codestreams written by OpenJPEG 2.5.4 from the samples of jpxSample, with
// the size, tiles, offsets and precincts the tests name.
const (
	jpxTiledRGB = "" +
		"/0//UQAvAAAAAAAUAAAADgAAAAAAAAAAAAAACAAAAAgAAAAAAAAAAAADBwEBBwEBBwEB/1IADAAAAAEBAgQEAAH/XAAKQEBISFBISFD/kAAKAA" +
		"AAAACcAAH/k9+AKAeD9MWzx9QIDB4c48fUCgufbNDPw+oDh9QHAPhCD9MED3+3D9fB84OD5wcB8gMPrO8MMr8QhUfB84OH1AcA+EMNnGcQWkUQ" +
		"eR/A+QNB84aD6gMgpS3gD5EZtEkA/38kuA/D6gWPtBY/ADAkv/6cbyTNbrKMJLgjwPkCQfOFgBEAIjwQox+affU/JH//kAAKAAEAAADyAAH/k8" +
		"+0FAdrqf1/z7QUDI5X/r/PtBQNSiYBW8HzhI+0Gg+oEA2St0sQfmYf/38QSlskw+oFn4A0/MGABsULpt8L/CFbzX8MO+PveIfA+QHPwBp+YMAO" +
		"rI8PzfQp238QgT+iIH/D6g2PtDofaFgY8J4TGyNy7aBqLV8/GkGaKSDbaWV9OwTQGt8ZlQL/BEMstth9D8faHX5hs/MJGRsegnd/F3yjSHci4X" +
		"8Z0fKOrWJXkogk+fwPA7c+V0FwB/9nx9oZPwC5+YQAGdSoFbqeP4hjSHWZGfXABtP+N+h2DB8fdY2gmpfE7/+QAAoAAgAAALYAAf+Tw+cEBHPP" +
		"tAwC5effgBgC47bD6gOPtA4faBgAy78Ej78KmNnH2gc/ADn5ggAKMm8LX2YL2wQ/x9oHH2gcfgBgBYtLCrIPCEbLx9oTH2g8PtBwFfCNhrrHkJ" +
		"m/B14WGJXstxexNiIY/3/PwCZ+ATPzBhXZijmB/3povwo7KzW86IozPxnpBb0N78/AJn4BMfgCgBXzeTy4PJHW0Q41uyIBFT29XQ/UGdxJ/5AA" +
		"CgADAAAA2QAB/5PH1AgKgkexz7QUCMc5NU3fgDAL+erqZW/H2gsHzgofaBgOaJZ3lgAIA4hzz8AePtA5+YGAC0jMy1P/fwnD1wcCBs/AFj7QOP" +
		"wAwA02K4pGBaHfBlgnx9obD6gqH2hIHV+lCB4zDL8EztRHIxFuRKvT2aPFZYwSrZ3jyyGscCnfmGT8AufmEBXforp1xi2OE+435xxCZKDx8Vtf" +
		"fwSfEYs8U/cmj+fPwC5+AVH4BAAcbXcJ+zafb+X8HxyX8QT5Oyyr2aMRgb9vu37Sf/+QAAoABAAAAOEAAf+Tz7QUC437mj/PtBQFBhpEXf8YMA" +
		"UcU+s3T8PqBIPnBwfUBgUSUVUKyj8L69/PwBZ+AHPzAw7H2bYZASV/BE1i35g0/ADh9oGADE7l1+DgC8HnCjNHw+oMj7QuPwCgC368gcqe908I" +
		"Fp2tH2dzjSZv5Au1bncU0VqX6CAQwDNmz8AyfgFz8wwcpy+zgR/9QNRke38ORVPbGGXUxrzl2A4e5DmZG7+KYPXOh8/ANn4Bs/MIC37+S2C53v" +
		"0Jknl8Pw5Ik1t/nnBCpEDHc38TP70yppkiZ/+QAAoABQAAAJUAAf+Tw+cEBL/H1AYKkX/PtAwKXQvD6gOH1AUD5wIKdE8FywfPwA5+AFD7QEAE" +
		"PNoBjwjPwA5+AEAEdqcEn8PqBo+0Hj8AcATGa7In1wPmYQEyxz8UtLdm1j/3z8AefgDT8wUSaO9lc3yvB648zTifEu2Pl2/H2gs/AFj8AMAGkZ" +
		"nx1waeQN1WCA9b/9k="
	jpxOddGray = "" +
		"/0//UQApAAAAAAAUAAAADQAAAAMAAAACAAAABwAAAAUAAAABAAAAAQABBwEB/1IADAAAAAEAAgQEAAH/XAAKQEBISFBISFD/kAAKAAAAAAAyAA" +
		"H/k8+0CAifwfOCg+cDAPhBAH8HB8D5AkD5AcAIgAjy/lsPgL8MHf+QAAoAAQAAAC0AAf+Tx9QGBqHfwfOCh9QHAPhCCy8L7L8MI6D5woAX/3Iw" +
		"7P+QAAoAAgAAADIAAf+Tx9QCAcHzgofUBQD4QQB/Bb8HwPkCQfODgBEACPL+Wws/KQwd/5AACgADAAAALAAB/5PPtAQHw+oCgfICgHwhAALfCY" +
		"gKP8HzhgAL6LoFSUn/kAAKAAQAAAAnAAH/k8+0DAt1L8PqAoPnCwD4Qgt/CaThi38N34D/kAAKAAUAAABBAAH/k8PnAgfH2gUfaBz8wQAILwLf" +
		"ywrbLn/PwDIfUBz8wUAWmzpHwrWPrWAzD78ALOsLZw4mR/+QAAoABgAAACkAAf+Tx9QEBt/D6gIBv8HzhIHyAoARAAVyUD8L3wK//5AACgAHAA" +
		"AAKgAB/5PH1AYKnkfPwAwMF7/AEMfaCz8wIAEO3aOtLw21/5AACgAIAAAAKQAB/5PH1AQIn8PqAgG/wfOEg+cHACIFclA/CVM/Ar//2Q=="
	jpxOddGrayLossy = "" +
		"/0//UQApAAAAAAAUAAAADQAAAAMAAAACAAAABwAAAAUAAAABAAAAAQABBwEB/1IADAAAAAEAAgQEAAD/XAARQl9SUAVQBVBHV9NX01di/5AACg" +
		"AAAAAALwAB/5PH5gQIfMH1AUD5wUA+EEABXwg/B8B8gSAfCEAI81F/C0H/kAAKAAEAAAAzAAH/k8PwAwZBEMH1AcH1AcAdCAuQvwi8nww/wB0O" +
		"A+QKAjrnC0Dxe7//kAAKAAIAAAAyAAH/k8PwAgHLwfUBQ+0DgHwggAFfBv9/B8B8gSB84QAI81F/D4A2P/+QAAoAAwAAADMAAf+Tx+YEBz/D7Q" +
		"KB84OAfCGABD8JiL8J/3/A+cNAHQgORm4JgScMgf+QAAoABAAAADUAAf+Tw/ADCxAvwfUBwfUCwB0ICyU/CaThhx8N38A+EWAOhgrfbAp/AIAR" +
		"/5AACgAFAAAARwAB/5PB9oEABz/H4AUfgBx+AGAGfwDmcwsG58fgGQfUCx+AQAzDwC5uYO+ejHF3fw4TCQ0HC2cZUpkXRVP/kAAKAAYAAAAkAA" +
		"H/k8PwAgVjw+0CAy/A+cHAfICABXPzC+v/kAAKAAcAAAAwAAH/k8PwAwJIPs/MEAwK1N/A+cHD7QWPwBAMEbcO4ieX5w2rYJ//kAAKAAgAAAAl" +
		"AAH/k8PwAgh4w+0CAy/A+cHA+cGABXPzCVM//9k="
	jpxRGBA = "" +
		"/0//UQAyAAAAAAAGAAAABQAAAAAAAAAAAAAABgAAAAUAAAAAAAAAAAAEBwEBBwEBBwEBBwEB/1IADAAAAAEAAQQEAAH/XAAHQEBISFD/kAAKAA" +
		"AAAABkAAH/k9+AWAaV0Yvl46wT2xE/34BYBp8+SxKzcqhMAX/fgFgGlbmiXZ00En/If9+AWAaV7zLJunCLLiu/wPkBgBWMM8D5AYAaUJbB84QA" +
		"GlCfWcPqBAAaVTff/9k="
	jpxOneTile = "" +
		"/0//UQApAAAAAAAGAAAABQAAAAAAAAAAAAAABgAAAAUAAAAAAAAAAAABBwEB/1IADAAAAAEAAQQEAAH/XAAHQEBISFD/kAAKAAAAAAAjAAH/k9" +
		"+AWAaV0Yvl46wT2xE/wPkBgBWMM//Z"
	jpxPrecincts = "" +
		"/0//UQApAAAAAAA0AAAABgAAAAAAAAAAAAAAGAAAAAYAAAAAAAAAAAABBwEB/1IADgEAAAEAAQEBAAEzRP9cAAdAQEhIUP+QAAoAAAAAAIYAAf" +
		"+T34DIBtEd/Sr0FuAC+NDMTMah6YsvxOzPdcw0f9+AgBXKeKfCSHL98XoYgoRV/3/D6gaH1Bc/MEA6ILl2O8E6z5LlYOl0156dfzsWbZXH2hk/" +
		"AOj8AgASbYU3al9sVX3nsR8LfhT9YwVaudugwDlyPwtrX/jlPrN//5AACgABAAAAlgAB/5PPtDQHcuaRSaI13BYe2RUn34DQIqDBaSYWjowgU4" +
		"yhS7c7Afua/GLa4G4lug/D6gSH1A0fgCAhivuBGa6Od4B/IY//f8/ATn4DMfgHgDbK/Q8t68IvggZj3kxccYC3OMsNzFAWNMOSzwZ/8h7izMi+" +
		"2fVNt+BfEkG/DYP/PSyg0FwcK1L18ziH/5AACgACAAAANQAB/5PPtCAFZ2YagX/7A8faD35g8fgCgA0ORX4A108OXPdmhAp/Dn11HY//2Q=="

	jpxExactTiles = "" +
		"/0//UQApAAAAAAATAAAACgAAAAMAAAACAAAACAAAAAQAAAADAAAAAgABBwEB/1IADAAAAAEAAQQEAAH/XAAHQEBISFD/kAAKAAAAAAAsAAH/k8" +
		"+0JAiH/Z0R7pZGH8D5AcD5AkAIgAlfPw+Czj8MP/+QAAoAAQAAAC0AAf+Tz7QoF+8kqTvR53Ryf8D5AcHzhIARAAlfPw+DGxgMP/+QAAoAAgAA" +
		"ACwAAf+Tz7QkCRkEzx1WvJlvwfODgfIEgBEADDmFD4LOPww//5AACgADAAAAOQAB/5PfgEgYbRGRSSD5oBfH2g8/AKj8AUAV9tJZJ53qFNv3/E" +
		"09WOf/fxMTx+VT/9k="

	jpxAtOne = "" +
		"/0//UQApAAAAAAAHAAAABgAAAAEAAAABAAAACAAAAAgAAAAAAAAAAAABBwEB/1IADAAAAAEAAQQEAAH/XAAHQEBISFD/kAAKAAAAAAAsAAH/k8" +
		"+0IAiHTZP0xqJ/wPkBwPkCwAiACWV/EDJX4sACv//Z"

	jpxOneWide = "" +
		"/0//UQApAAAAAAAEAAAABgAAAAMAAAABAAAACAAAAAgAAAAAAAAAAAABBwEB/1IADAAAAAEAAgQEAAH/XAAKQEBISFBISFD/kAAKAAAAAAAaAA" +
		"H/k8/ADgPkBghVSwVyU//Z"

	jpxOneHigh = "" +
		"/0//UQApAAAAAAAGAAAABAAAAAEAAAADAAAACAAAAAQAAAAAAAAAAAABBwEB/1IADAAAAAEAAgQEAAH/XAAKQEBISFBISFD/kAAKAAAAAAAbAA" +
		"H/k8/AEgfODAgXwn8Fcpv/2Q=="

	jpxPrecinctsDown = "" +
		"/0//UQApAAAAAAAGAAAANAAAAAAAAAAAAAAABgAAABgAAAAAAAAAAAABBwEB/1IADgEAAAEAAQEBAAEzRP9cAAdAQEhIUP+QAAoAAAAAAF8AAf" +
		"+T34DAEhbSPi0kvOsTpdoNeWdhDvUNOsbSvHYez7QwHOeqeF+a1TQD/dSrwfOIAB8DnzseOWEfz8AiH1A0fgCAH513AxA7Wh8d+f2BWH8d99cf" +
		"/5AACgABAAAAiQAB/5PPtDgXz/tjqJgNcU4Xtbe+n8+0YA55ZBm8irpS4R6A6BVe3aHQ+MxkvSlIZ8/AKh9QJH4AYBexHtwqauOylFEWl9uPFq" +
		"9Hz8BiPtDI/AIACL1UIbMiZN8WWE15cQi+FnMJHnW716zfF/jCrlBYqKqlYH1/Iar1AfCHtV//kAAKAAIAAAAqAAH/k8+0HBLN4w8RAH/PwBoH" +
		"yA4AQgdsZNiwkxPGwRP/2Q=="

	jpxOnePixel = "" +
		"/0//UQApAAAAAAADAAAAEgAAAAIAAAARAAAAEAAAABAAAAABAAAAEAABBwEB/1IADAAAAAEAAwQEAAH/XAANQEBISFBISFBISFD/kAAKAAAAAA" +
		"ASAAH/k9+YCAf/2Q=="

	// 21x13 from 3,2 in tiles of 16x16, three levels, precincts of 8x8 and
	// code-blocks of 4x4, two layers, in the three orders that go by position.
	jpxRPCL = "" +
		"/0//UQAvAAAAAAAYAAAADwAAAAMAAAACAAAAEAAAABAAAAAAAAAAAAADBwEBBwEBBwEB/1IADwECAAIAAgAAAAERIjP/XAAKQEBISFBISFD/ZAAl" +
		"AAFDcmVhdGVkIGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAAJkAAH/k8+wCAgvwM+kEAi/9ADPpBAIb/QAgMfUBAalgM+0DAX8L4DH" +
		"1AYFY2fOCAYk/UAgp4DPtAwLR7eAz7QMBaU/gM+0FA16e3KDyIAA6f2AYNxZo4DPtBgExMU6qn+AwDoMD5AQAwZ/gMAQw+oCgBCAAwdHC4DAOgwf" +
		"OCgDoIADB7sKgMHzgoPnCQD4Qws/Bo3ZPw5gf4DD6gOPtBY/AFALXt8ONXeJqQ/KhQ1/gMHzg4+0Fh9oIAWjfw3Op4SCDBbytIDAOhQPkBQAhAIf" +
		"Cy8Kk4IMTMHzgp+AJ+ACCkkMTSlfPoDH2gcPqBIfaBgK9osG6v9/BwifyIAQfv3gcfaCx+AMvzN/EEPPZ4YPaU0aQL+nBAM3x9oN9oHD7QYN15t6" +
		"4n/rO38FmMqQQ3+REAbSx9oLH2gv3gYMMuZUTw5+SDJPAdGBgMD5AYAJZSeAwPkBgA5ZsoDB84UADlm3LX+AwPkBgBvvL4DB84WPtBIfaBgbLoDl" +
		"qCDFSucbNp+Az8AifgDR+AMAIYumsV0NOZwhTKguM+AahpURBX+AwfOEABFovoSAx9oXH2gkfgCgHdV8G+y7yKma1VIUd76rE+nBudeAz8AqH1Ac" +
		"fgCAH4NN6pWp1JRirxTZpRs9ln+Az8A2PtB4/AHAIDhpRaUrgmrGEF/8Vxm8G17QxT8X3pgyNbtvgM/AQn4BcfgDgCTDWzBvemF034KhjeNvGV8P" +
		"cwgSEopA9hgHfw+crrWXI2+Az8BGPtCI/AHAIxT5CB14jKV/tBJobzHc3j8K+jFDQcsc8wSr5W1ErV//kAAKAAEAAAGwAAH/k4DPtAwCdV+Aw+cE" +
		"CtuAw+cEAyPIgAvL/YBgJEangMfUCgf32Am/gMHyBACmzxOAx9oJPwBZ+YMAC/Bvfwt+Z/HtDWEuz10DgMHzg5+ANH4AoAw2jwtOXqsjbxBopvbb" +
		"gMPqAo+0Fn5gwAkeCNgvBZQPmIAOtA2Ax9oLH2gsPtBABdTjNycHdOzHBAScnhCnBguoKsPqBftA4faCgAw0iby/BLkHAXhenpGnwBgLWf7D6gX6" +
		"gKfmDAuBh2t/02cM7Ici/n+Ax9oXH2hEfgEAFC+aHB1qqfbmjJ8Mc5bTSLEn7AzGmRqmGKwPgMfaEz8AiPwBwBsw3rMKTfY4vxSnNogFwab4Dn2S" +
		"CQn/f4DH2hU/ALj8AYAYT7UvqHcJRM1/C3zTUqWQ5n6DR38Lkm6UAX+Az8AuPtBY/AEAJMP0Hr3s0UBuiGwG8+BvfyC+yp+Az8A+fgFR+AMAID+C" +
		"KXsJssehoslT5JJvDkjrDGd5qJghjxi3sRxpaIDH2h0/ALj8AgAPR6jDnch7ql5Qs+P/LAv2Vb/8EQYmUu1TDzRUKvjY0y//2Q=="

	jpxPCRL = "" +
		"/0//UQAvAAAAAAAYAAAADwAAAAMAAAACAAAAEAAAABAAAAAAAAAAAAADBwEBBwEBBwEB/1IADwEDAAIAAgAAAAERIjP/XAAKQEBISFBISFD/ZAAl" +
		"AAFDcmVhdGVkIGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAAJkAAH/k8+wCAgvwIDAOgwPkBADBn+AwPkBgAllJ8+kEAi/9ACAwBDD" +
		"6gKAEIADB0cLgMD5AYAOWbLPpBAIb/QAgMA6DB84KAOggAMHuwqAwfOFAA5Zty1/gMfUBAalgMHzgoPnCQD4Qws/Bo3ZPw5gf4DA+QGAG+8vgM+0" +
		"DAX8L4DD6gOPtBY/AFALXt8ONXeJqQ/KhQ1/gMHzhY+0Eh9oGBsugOWoIMVK5xs2n4DH1AYFY2eAwfODj7QWH2ggBaN/Dc6nhIIMFvK0gM/AIn4A" +
		"0fgDACGLprFdDTmcIUyoLjPgGoaVEQV/zggGJP1AIKeAwDoUD5AUAIQCHwsvCoDB84QAEWi+hIDPtAwLR7eTggxMwfOCn4An4AIKSQxNKV8+gMfa" +
		"Fx9oJH4AoB3VfBvsu8ipmtVSFHe+qxPpwbnXgM+0DAWlP4DH2gcPqBIfaBgK9osG6v9/BwifgM/AKh9QHH4AgB+DTeqVqdSUYq8U2aUbPZZ/gM+0" +
		"FA16e3KDyIAQfv3gcfaCx+AMvzN/EEPPZ4YPaU0aQL+Az8A2PtB4/AHAIDhpRaUrgmrGEF/8Vxm8G17QxT8X3pgyNbtvyIAA6f2AYNxZo6cEAzfH" +
		"2g32gcPtBg3Xm3rif+s7fwWYypBDf4DPwEJ+AXH4A4Akw1swb3phdN+CoY3jbxlfD3MIEhKKQPYYB38PnK61lyNvgM+0GATExTqqf5EQBtLH2gsf" +
		"aC/eBgwy5lRPDn5IMk8B0YGAz8BGPtCI/AHAIxT5CB14jKV/tBJobzHc3j8K+jFDQcsc8wSr5W1ErV//kAAKAAEAAAGwAAH/k4DPtAwCdV+Ax9oJ" +
		"PwBZ+YMAC/Bvfwt+Z/HtDWEuz10DgMfaFx9oRH4BABQvmhwdaqn25oyfDHOW00ixJ+wMxpkaphisD4DD5wQK24DB84OfgDR+AKAMNo8LTl6rI28Q" +
		"aKb224DH2hM/AIj8AcAbMN6zCk32OL8UpzaIBcGm+A59kgkJ/3+Aw+cEAyOAw+oCj7QWfmDACR4I2C8FlA+YgA60DYDH2hU/ALj8AYAYT7UvqHcJ" +
		"RM1/C3zTUqWQ5n6DR38Lkm6UAX/IgAvL/YBgJEangMfaCx9oLD7QQAXU4zcnB3TsxwQEnJ4QgM/ALj7QWPwBACTD9B697NFAbohsBvPgb38gvsqf" +
		"gMfUCgf32Am/pwYLqCrD6gX7QOH2goAMNIm8vwS5BwF4Xp6RgM/APn4BUfgDACA/gil7CbLHoaLJU+SSbw5I6wxneaiYIY8Yt7EcaWiAwfIEAKbP" +
		"E6fAGAtZ/sPqBfqAp+YMC4GHa3/TZwzshyL+f4DH2h0/ALj8AgAPR6jDnch7ql5Qs+P/LAv2Vb/8EQYmUu1TDzRUKvjY0y//2Q=="

	jpxCPRL = "" +
		"/0//UQAvAAAAAAAYAAAADwAAAAMAAAACAAAAEAAAABAAAAAAAAAAAAADBwEBBwEBBwEB/1IADwEEAAIAAgAAAAERIjP/XAAKQEBISFBISFD/ZAAl" +
		"AAFDcmVhdGVkIGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAAJkAAH/k8+wCAgvwIDAOgwPkBADBn+AwPkBgAllJ4DH1AQGpYDB84KD" +
		"5wkA+EMLPwaN2T8OYH+AwPkBgBvvL84IBiT9QCCngMA6FA+QFACEAh8LLwqAwfOEABFovoSAz7QUDXp7coPIgBB+/eBx9oLH4Ay/M38QQ89nhg9p" +
		"TRpAv4DPwDY+0Hj8AcAgOGlFpSuCasYQX/xXGbwbXtDFPxfemDI1u2/PpBAIv/QAgMAQw+oCgBCAAwdHC4DA+QGADlmygM+0DAX8L4DD6gOPtBY/" +
		"AFALXt8ONXeJqQ/KhQ1/gMHzhY+0Eh9oGBsugOWoIMVK5xs2n4DPtAwLR7eTggxMwfOCn4An4AIKSQxNKV8+gMfaFx9oJH4AoB3VfBvsu8ipmtVS" +
		"FHe+qxPpwbnXyIAA6f2AYNxZo6cEAzfH2g32gcPtBg3Xm3rif+s7fwWYypBDf4DPwEJ+AXH4A4Akw1swb3phdN+CoY3jbxlfD3MIEhKKQPYYB38P" +
		"nK61lyNvz6QQCG/0AIDAOgwfOCgDoIADB7sKgMHzhQAOWbctf4DH1AYFY2eAwfODj7QWH2ggBaN/Dc6nhIIMFvK0gM/AIn4A0fgDACGLprFdDTmc" +
		"IUyoLjPgGoaVEQV/gM+0DAWlP4DH2gcPqBIfaBgK9osG6v9/BwifgM/AKh9QHH4AgB+DTeqVqdSUYq8U2aUbPZZ/gM+0GATExTqqf5EQBtLH2gsf" +
		"aC/eBgwy5lRPDn5IMk8B0YGAz8BGPtCI/AHAIxT5CB14jKV/tBJobzHc3j8K+jFDQcsc8wSr5W1ErV//kAAKAAEAAAGwAAH/k4DPtAwCdV+Ax9oJ" +
		"PwBZ+YMAC/Bvfwt+Z/HtDWEuz10DgMfaFx9oRH4BABQvmhwdaqn25oyfDHOW00ixJ+wMxpkaphisD8iAC8v9gGAkRqeAx9oLH2gsPtBABdTjNycH" +
		"dOzHBAScnhCAz8AuPtBY/AEAJMP0Hr3s0UBuiGwG8+BvfyC+yp+Aw+cECtuAwfODn4A0fgCgDDaPC05eqyNvEGim9tuAx9oTPwCI/AHAGzDeswpN" +
		"9ji/FKc2iAXBpvgOfZIJCf9/gMfUCgf32Am/pwYLqCrD6gX7QOH2goAMNIm8vwS5BwF4Xp6RgM/APn4BUfgDACA/gil7CbLHoaLJU+SSbw5I6wxn" +
		"eaiYIY8Yt7EcaWiAw+cEAyOAw+oCj7QWfmDACR4I2C8FlA+YgA60DYDH2hU/ALj8AYAYT7UvqHcJRM1/C3zTUqWQ5n6DR38Lkm6UAX+AwfIEAKbP" +
		"E6fAGAtZ/sPqBfqAp+YMC4GHa3/TZwzshyL+f4DH2h0/ALj8AgAPR6jDnch7ql5Qs+P/LAv2Vb/8EQYmUu1TDzRUKvjY0y//2Q=="

	// 19x13 gray, reversible, its lower bit-planes not sent; and the samples
	// OpenJPEG 2.5.4 decodes it to.
	jpxTruncated = "" +
		"/0//UQApAAAAAAATAAAADQAAAAAAAAAAAAAAEwAAAA0AAAAAAAAAAAABBwEB/1IADAAAAAEAAgAAAAH/XAAKQEBISFBISFD/ZAAlAAFDcmVhdGVk" +
		"IGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAAAsAAH/k++HuDASC9V/o7JKFEJG5xFGLHgwH7RxXAAEH1PlgP/Z"

	jpxTruncatedOpenJPEG = "" +
		"AAAAECAsOERQWWJrdJzEvLS0tAAADh0sN0NOWmp7hY+sysvNzc0ADhwqOENOWWV8lJ+rvdDb5ubmEB0qN0ROWWRviKGnrs7uuoeHhyAsOERQWmVv" +
		"epSusLLf/5ooKCggLz5NXGp5h5agq6+0m4NRHx8fIDJEVmh6jaCzraivtlgACBcXFyA1Sl90hJWmt8jZqHhCDSlGRkYgOFBogI+erbzj/6I6LSBL" +
		"dnZ2IDhQaICWrcPawal4SEI8YISEhCA4UGiAnrza+J9HT1dYWXaTk5MgOFBogJ+/3v6VLT1NW2mFoaGhIDhQaIChwuP/jBQsRF96lbCwsA=="
)

// Three components coded alike but for what a COC gives each, put together
// from one codestream OpenJPEG 2.5.4 wrote for each component (CPRL, one
// tile, one layer: a component's packets follow one another); OpenJPEG
// reads each back to jpxSample. 19x11.
const (
	// The main header's COD: 3 levels, code-blocks of 4x4, 5/3. COC: the
	// second 1 level and code-blocks of 8x8, the third 2 levels and the 9/7
	// wavelet; a QCC for each.
	jpxCOC = "" +
		"/0//UQAvAAAAAAATAAAACwAAAAAAAAAAAAAAEwAAAAsAAAAAAAAAAAADBwEBBwEBBwEB/1IADAAEAAEAAwAAAAH/UwAJAQABAQEAAf9TAAkCAAIA" +
		"AAAA/1wADUBASEhQSEhQSEhQ/10ACAFAQEhIUP9dABICQl9SUAVQBVBHV9NX01di/5AACgAAAAACYQAB/5PPtCAIvXILbdl+T8PqBYPnBx+AGA2X" +
		"gmB/CpvVC2ip4/aE31AmP2hX7QTH8AufUBgaS8qXMGoyC48LoO8vHbRvZ7mcHalVHwA9Ox8au/SeHN6UaF6MKQr7w+j+0H36gN+0GaX7Qj/gCv2g" +
		"bR/gEf8AE/gBgB8+RtC8HlAOL98KhFbaJQ8fPkbQux1NFw9lfW2vCyp5H3V+HWatsn8QHwwJBe/gXX2hoBIe5cfFQcPWN+HpHILPh0qnFqBvJSVH" +
		"mWES1LmRlGNdWRs4h2hgW4/CuLgyqY8ReFwUxODucSbRDDgr4/aJftBc/gI/wCcfwDf4AgAvB9/yJkx4rn8Kuwf3kQzT/38JeRUbHy7FbQjv46Jj" +
		"m7/t0A58b/9/BzKiDW8Z9IfPKeI2N4eVRvwYK3//fxeYVF/j+YhfgCAIOiyGvcDYJe5LCZu53ZcJBQTDX+H7Q2+oEx/AO/gC4/gH32ggFOPBoMib" +
		"4cmLVXRbpwGoez8ZLIu8Wybh7JTE3kQNSQGnJE6vGQGGNc1K1gnbNcam4mHfC6FH7/GfUFX2h+fqBP4BN9oTfOC4z6gr+Aj/YBc+oEvtBYfID432" +
		"g/8Alv2gt9oJfaCwdBAk3vqm+hmSRUSLGVaaLyqUW0PGZDSuS7VvAkUdPxH0mlYwcV0yHw8yNyhGYgz3jwXOJCNf9P81GNnyvwE/sr0PEhMxBp8m" +
		"Q1x6eMp/DFrZeqa5gZXC/38MyiE8D+J0Jr8DkH8k42Z3fZnrChZCVOBGBumrA27z2Eahj/9/Ani9138Njzk/Dhy1b98H/9k="
	// COD: 2 levels, code-blocks of 8x8. COC: the second precincts of 8x8
	// at 3 levels, the third no level at all.
	jpxCOCPrecincts = "" +
		"/0//UQAvAAAAAAATAAAACwAAAAAAAAAAAAAAEwAAAAsAAAAAAAAAAAADBwEBBwEBBwEB/1IADAAEAAEAAgEBAAH/UwANAQEDAAAAAQARIjP/UwAJ" +
		"AgAAAAAAAf9cAApAQEhIUEhIUP9dAA4BQEBISFBISFBISFD/XQAFAkBA/5AACgAAAAACyAAB/5PfgJAGtjEOH6mloFrRlV1lemyglivH2hcfaGx+" +
		"AcAaTS6L23GT0tRmgR14Ppce1tVJIwsN9xsavYBX5XgYH2BNaV+3EeP2hd9QHl9oV/AGx/AK/gBAM8UNHEo0S6CnaAYOMpszz9x4N6blfzsfD2QG" +
		"+E4/NAMqKCJHtgj/fw/334AQBx/B84GH1AUH1AQJBr8Jn8D5AcHzg4PqAxB7fxB7bxCArMHzhIPnCQ+0ECR3/38kd/9/JHf/f8fUBAVvwDoM/ACg" +
		"+oCAAQSfAs/D6gSfgDQ+0EAQf1XAC33lDRw/C3lKMcfaET8AmPwBwBqVAj1sFMd/GkGT9PUVByJJANvFdZHGP8fUAgfH2gQEN8faBz8AOPwAwAuw" +
		"ZwwkJgrJt8faBz8AWH2gYAnsagdN6hoiC3/bx9QEAz/D6gIDH8Hzg5+AHH4AYARDfwuv0QE6o8faDT8AWPwAwA8yNn5Jvw/0h/9nDhy7x9QEAs/A" +
		"OggHwPkBR9oHD7QQCX8KnWkKov9/x9oLB84KH2gQGOGUZLIDMw/Xx9QCAYDA+QFH2gMD5wQEPwkFf8faBT8AOPwAQArjAuYfBPv+AjfaIb9oh+0Q" +
		"7+0NvtEb7RD9ol+0R/aG79oZ+0N37Q79od/tChIL0z/SSZk0yEFMryk8uTl/ENuxLDOoBq5fx2/S1TIhrxJa/lRoVTu/RgmsJpH/C58DRkjbZNnr" +
		"l4UdUitNLL2vCDThPVoUv1iJCMf42xFQ50akU6jKDmLTFiU8VsB/Ghd1E/tTGnHCnbaRYlZSSQ5VUGh0LcvATanLffn4LcLevxDiIcCJI2twfWRp" +
		"NUqUhV8fCNtfb8YHdOWJd5VJ1yBzLccubhlzRK46ywItj1hN/o3XhjkN8CcGg0wTNcZTHlsOs3AelQpQ0iCoJBg8iXkDgzXABlNtv8F4B+1E0//Z"
	// The main header: COD 1 level in LRCP order, the second component 3
	// levels by a COC, and a QCC for it with three guard bits, not two. The
	// tile: COD in CPRL order and QCD of 2 levels, which the second component
	// takes, and for the third a COC and a QCC of 3 levels.
	jpxCOCInTile = "" +
		"/0//UQAvAAAAAAATAAAACwAAAAAAAAAAAAAAEwAAAAsAAAAAAAAAAAADBwEBBwEBBwEB/1IADAAAAAEAAQAAAAH/UwAJAQADAAAAAf9cAAdAQEhI" +
		"UP9dAA4BYEBISFBISFBISFD/kAAKAAAAAAKVAAH/UgAMAAQAAQACAAAAAf9cAApAQEhIUEhIUP9TAAkCAAMAAAAB/10ADgJAQEhIUEhIUEhIUP+T" +
		"7+AffaCABqYPjg5PQjCI/Nr5hzsfAvbLbeP2hN9QJj9oV+0Ex/ALn1AYGkvKlzBqMguPC6DvLx20b2e5nB2pVR8APTsfGrv0nhzelGhejCkK+8Po" +
		"/tB9+oDftBml+0I/4Ar9oG0f4BH/ABP4AYAfPkbQvB5QDi/fCoRW2iUPHz5G0LsdTRcPZX1trwsqeR91fh1mrbJ/EB8MCQXv4B0+oEAGwnc/EkEZ" +
		"mVxU0XIVfwl9oePi+oK/aCZ/AO/gCY/gGfwBQB9nYxSQD1Nz47UL+XB7FC+cksg5phCIPOXQDtMMIDwwDH+vfB/+cYgP43mHCxRUQX/xnzhP2hH+" +
		"0D/aDftBf2gXMfOE/gE/8AX+ALHzgv4AfG+0E/gD99oH/ADvtAv4AIAkd/9/GpUCPWwUx38J7GoPMjZ+Sb8Y4ZRksgrjJHf/fxpBk/T1FQciSQdN" +
		"6hoiD/SH/2cDMwLmHyR3/38A28V1kcY/C3/bDhy7D9cE34A4CAGIAbxLN8faCx9oJH4AYAtJCytnCmnsfwvgF+H6gv8oEz+Ab/AFx/APn1AgFCHg" +
		"wZraSEJouMELEvJ/IUNltAMfr6R8SXScfwsMKll/GQGJZXmZy8Zsx+6Z3+f9C5uqr/M+oEvtCc/UBfwBb7Qb9QFzfaC/wC/+ANPqA/4AsfOB4/wB" +
		"P4BP/AC/gBfwAwAk43YPAbN4LVU6RNNvAq8R5znGnw8yNnQ1zwefJHIuu38BP7K6Xq5yGMwS7wxa1+NElwzMfw/0h/9nBCTjdhkJ2WASzr0BVyMC" +
		"qw23Dhy7/9k="
)

// Samples of fewer than 8 bits: jpxSample cut to that many, 13x5, 3 levels.
// OpenJPEG 2.5.4 wrote them as 8 bits, each sample raised by 2^7 - 2^(p-1),
// and the precision in SIZ was then set to p, which leaves the data as it
// is; OpenJPEG reads each back to the samples. The RGB one has the reversible
// colour transform.
const (
	jpxOneBit = "" +
		"/0//UQApAAAAAAANAAAABQAAAAAAAAAAAAAADQAAAAUAAAAAAAAAAAABAAEB/1IADAAAAAEAAgQEAAH/XAAKQEBISFBISFD/ZAAlAAFDcmVhdGVk" +
		"IGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAAAZAAH/k4CAoAigBEAB2AiQ/9k="
	jpxTwoBits = "" +
		"/0//UQApAAAAAAANAAAABQAAAAAAAAAAAAAADQAAAAUAAAAAAAAAAAABAQEB/1IADAAAAAEAAgQEAAH/XAAKQEBISFBISFD/ZAAlAAFDcmVhdGVk" +
		"IGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAAA0AAH/k8AiCz/AEUARQD4QgAt/An8L6MARwBHAPhGAAwCaBrmlDB+KcVqP/9k="
	jpxFourBits = "" +
		"/0//UQApAAAAAAANAAAABQAAAAAAAAAAAAAADQAAAAUAAAAAAAAAAAABAwEB/1IADAAAAAEAAgQEAAH/XAAKQEBISFBISFD/ZAAlAAFDcmVhdGVk" +
		"IGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAABNAAH/k8D4RBPhSm3A+QHAfCJAfIDAEfQeCk71vwciP8D5BcD5BUB8gUAjqlYlc/a8" +
		"vjdmXwsaXzDhf38KD38FlqJ7Z//Z"
	jpxFiveBits = "" +
		"/0//UQApAAAAAAANAAAABQAAAAAAAAAAAAAADQAAAAUAAAAAAAAAAAABBAEB/1IADAAAAAEAAgQEAAH/XAAKQEBISFBISFD/ZAAlAAFDcmVhdGVk" +
		"IGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAABRAAH/k8D4RQd4q7cvwPkCQHwhwPnBgATX+/sBdk8HoC3B84yB8gqD6ggK+3W/Zif8" +
		"uyb0lZkKmayAzQfgGVEHHMooWc/1oN//2Q=="
	jpxFourBitsRGB = "" +
		"/0//UQAvAAAAAAANAAAABQAAAAAAAAAAAAAADQAAAAUAAAAAAAAAAAADAwEBAwEBAwEB/1IADAAAAAEBAgQEAAH/XAAKQEBISFBISFD/ZAAlAAFD" +
		"cmVhdGVkIGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAADXAAH/k8D4RQWhSLa7wfIGBUUW35U/wPhEBNN2VsB8IkB8IUA+EIAQ5+lv" +
		"DscGkcD5AkD5AcB8gMAFUYQvBBleAvw3wHwiwHwhwD4QgAwbQlm/A5J/C7nAfCVA+QRAfIJACp67xulguS4ujxKfIaYAuCodB5CkVzGj0zi/wfOO" +
		"g+cVA+cSHqVXKsBcaSj0M0Jn3KYjaYrkCBozrcJMGvIyj+BhFEEHwfONgfILgfOHI6qfOv8ESQmk/N4YjwtMKQ1TgaUWpWB/DXOsWmEUuv/Z"
)

// jpxSample as 8 bits in a SIZ set to 12 afterwards: the samples are
// 1,920 more, which OpenJPEG reads back.
const jpxTwelveBits = "" +
	"/0//UQApAAAAAAANAAAABQAAAAAAAAAAAAAADQAAAAUAAAAAAAAAAAABCwEB/1IADAAAAAEAAgQEAAH/XAAKQEBISFBISFD/ZAAlAAFDcmVhdGVk" +
	"IGJ5IE9wZW5KUEVHIHZlcnNpb24gMi41LjT/kAAKAAAAAAAcAAH/k9+ASAesOWcfqQp1Z4CA/9k="

// jpxSample is component c of the pixel x, y of every codestream above.
func jpxSample(x, y, c int) byte {
	return byte(x*[]int{11, 3, 7, 23}[c] + y*[]int{5, 17, 9, 2}[c] + x*y*(c+1))
}

func jpxStream(t *testing.T, code string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(code)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// jpxPut writes v over the 32 bits at offset at of the SIZ segment: 8 is Xsiz,
// and so on in fours through Ysiz, XOsiz, YOsiz, XTsiz, YTsiz, XTOsiz, YTOsiz.
func jpxPut(b []byte, at int, v uint32) []byte {
	b = bytes.Clone(b)
	binary.BigEndian.PutUint32(b[at:], v)
	return b
}

// Only the first tile of a JPEG 2000 image was decoded, and its samples were
// returned under the size of the whole image.
func TestJPXDecodesEveryTile(t *testing.T) {
	for _, c := range []struct {
		name, code  string
		w, h, ncomp int
		mayDiffer   int
	}{
		{"one tile", jpxOneTile, 6, 5, 1, 0},
		{"a colour transform over three of four components", jpxRGBA, 6, 5, 4, 0},
		{"RGB in tiles of 8x8", jpxTiledRGB, 20, 14, 3, 0},
		{"tiles and image at odd offsets", jpxOddGray, 17, 11, 1, 0},
		{"the same with the 9/7 wavelet", jpxOddGrayLossy, 17, 11, 1, 2},
		{"tiles that begin inside a precinct", jpxPrecincts, 52, 6, 1, 0},
		{"the same downwards", jpxPrecinctsDown, 6, 52, 1, 0},
		{"a grid from 3,2 whose last tiles are whole", jpxExactTiles, 16, 8, 1, 0},
		{"one column at an odd place", jpxOneWide, 1, 5, 1, 0},
		{"one row at an odd place", jpxOneHigh, 5, 1, 1, 0},
		{"one pixel, its lower levels empty", jpxOnePixel, 1, 1, 1, 0},
		// Read as LRCP, they came out as noise (pdf-go-vvc3).
		{"RPCL, tiles, precincts and layers", jpxRPCL, 21, 13, 3, 0},
		{"PCRL, the same", jpxPCRL, 21, 13, 3, 0},
		{"CPRL, the same", jpxCPRL, 21, 13, 3, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			px, ncomp, w, h, err := jpxDecode(jpxStream(t, c.code))
			if err != nil {
				t.Fatal(err)
			}
			if w != c.w || h != c.h || ncomp != c.ncomp || len(px) != w*h*ncomp {
				t.Fatalf("%dx%d, %d components, %d samples", w, h, ncomp, len(px))
			}
			for i, got := range px {
				x, y := i/ncomp%w, i/ncomp/w
				want := jpxSample(x, y, i%ncomp)
				if d := int(got) - int(want); d > c.mayDiffer || d < -c.mayDiffer {
					t.Fatalf("component %d at %d,%d is %d, want %d", i%ncomp, x, y, got, want)
				}
			}
		})
	}
}

// 64x16 in one tile, one level, precincts of 8x8 and then 16x16, code-blocks
// of 4x4, written by OpenJPEG 2.5.4 and given packet markers afterwards. The
// left half is 128, so the first precinct of each resolution has nothing to
// send: its packet is the single zero bit, as Kakadu writes it. Each stream
// decodes in OpenJPEG to jpxMarked.
const (
	// SOP before every packet and EPH after every packet header.
	jpxSOPEPH = "" +
		"/0//UQApAAAAAABAAAAAEAAAAAAAAAAAAAAAQAAAABAAAAAAAAAAAAABBwEB/1IADgcAAAEAAQAAAAEzRP9cAAdAQEhIUP9kACUAAUNyZWF0ZWQg" +
		"YnkgT3BlbkpQRUcgdmVyc2lvbiAyLjUuNP+QAAoAAAAAAocAAf+T/5EABAAAAP+S/5EABAAB0H5Aj8gU/5IimgRBH80+gz//kQAEAALr7RH+Alfa" +
		"JX2iQP+SABWe81+nyJwWdWUQAmd77z8Ut7yRzwxxj5Y6I8HpnhzpWboNmzI23SEtfCSCyMLBLcBhth8ReEz0y1qPNDOPQGK3E8V9Uz//kQAEAAPv" +
		"4CV9ohfaI32iQP+SEhjQS3v+AmuCcb6CUAjVmIPfDY5ggHiSjpfC1Q1pRPHKgRLhVbubkNTmEohjjADXZCVPEXwRx6HHq0S6dAtt3hqacA5//5EA" +
		"BAAEAP+S/5EABAAF0P1Ar9QNQfnBvzhKH7QN+0GA/5IimgRBFx/NPoOMXyPI5yBD1lcjxUcgPzqo/3//kQAEAAbj9oV+0J/aHftDM/gGfwDf4CH8" +
		"BDH8An+AR/AJ/gEA/5IHP744veeu56MPFzMkxnRJMcp7Ffdwvy1zwskQdrLKobsJ7xcnRfWIl3p1yW8WqQ8RpHQROjWpkj8UlWHtkHrgavt79FEw" +
		"Ffdip5IChEBYYeumDkNVryAkOuMscFnJcy4GgplZtB8WpEKXiL0oOs8AEB1U4CItPwx6dfVcU9gW0hsPjvW4smGT/5EABAAH4/aE/tC/2h/7Q/P4" +
		"Bn8A/3AT/gI5fgEfzB78Am/AKP+SChtIm/zfT/x/FdoVUQFedn5XrX8ABNRIy67MVXdQRG8tf78V2hUPDOpYGKtScnhohYcHOBrz4aM1ZbpDjV8M" +
		"H99K069aEZpSIwHH/38AD9ufPThK4hEsOlEaq5heYiR2GjZ3rjzHDCkrmW/kksbBoAsbuz0Riui4QyMXk3iL5J8Rg5gC69He4X8AKQvzZc5/+jCH" +
		"/9k="
	// EPH alone.
	jpxEPH = "" +
		"/0//UQApAAAAAABAAAAAEAAAAAAAAAAAAAAAQAAAABAAAAAAAAAAAAABBwEB/1IADgUAAAEAAQAAAAEzRP9cAAdAQEhIUP9kACUAAUNyZWF0ZWQg" +
		"YnkgT3BlbkpQRUcgdmVyc2lvbiAyLjUuNP+QAAoAAAAAAlcAAf+TAP+S0H5Aj8gU/5IimgRBH80+gz/r7RH+AlfaJX2iQP+SABWe81+nyJwWdWUQ" +
		"Amd77z8Ut7yRzwxxj5Y6I8HpnhzpWboNmzI23SEtfCSCyMLBLcBhth8ReEz0y1qPNDOPQGK3E8V9Uz/v4CV9ohfaI32iQP+SEhjQS3v+AmuCcb6C" +
		"UAjVmIPfDY5ggHiSjpfC1Q1pRPHKgRLhVbubkNTmEohjjADXZCVPEXwRx6HHq0S6dAtt3hqacA5/AP+S0P1Ar9QNQfnBvzhKH7QN+0GA/5IimgRB" +
		"Fx/NPoOMXyPI5yBD1lcjxUcgPzqo/3/j9oV+0J/aHftDM/gGfwDf4CH8BDH8An+AR/AJ/gEA/5IHP744veeu56MPFzMkxnRJMcp7Ffdwvy1zwskQ" +
		"drLKobsJ7xcnRfWIl3p1yW8WqQ8RpHQROjWpkj8UlWHtkHrgavt79FEwFfdip5IChEBYYeumDkNVryAkOuMscFnJcy4GgplZtB8WpEKXiL0oOs8A" +
		"EB1U4CItPwx6dfVcU9gW0hsPjvW4smGT4/aE/tC/2h/7Q/P4Bn8A/3AT/gI5fgEfzB78Am/AKP+SChtIm/zfT/x/FdoVUQFedn5XrX8ABNRIy67M" +
		"VXdQRG8tf78V2hUPDOpYGKtScnhohYcHOBrz4aM1ZbpDjV8MH99K069aEZpSIwHH/38AD9ufPThK4hEsOlEaq5heYiR2GjZ3rjzHDCkrmW/kksbB" +
		"oAsbuz0Riui4QyMXk3iL5J8Rg5gC69He4X8AKQvzZc5/+jCH/9k="
)

func jpxMarked(x, y int) byte {
	if x < 32 {
		return 128
	}
	return jpxSample(x, y, 0)
}

// The EPH after an empty packet's header was left in place: it hid the next
// packet's SOP and was read as that packet's header, so a precinct after an
// empty one decoded to garbage.
func TestJPXMarkersAfterEmptyPackets(t *testing.T) {
	for _, c := range []struct{ name, code string }{
		{"SOP and EPH", jpxSOPEPH},
		{"EPH", jpxEPH},
	} {
		t.Run(c.name, func(t *testing.T) {
			px, ncomp, w, h, err := jpxDecode(jpxStream(t, c.code))
			if err != nil {
				t.Fatal(err)
			}
			if w != 64 || h != 16 || ncomp != 1 || len(px) != w*h {
				t.Fatalf("%dx%d, %d components, %d samples", w, h, ncomp, len(px))
			}
			for i, got := range px {
				if want := jpxMarked(i%w, i/w); got != want {
					t.Fatalf("at %d,%d: %d, want %d", i%w, i/w, got, want)
				}
			}
		})
	}
}

// A COC was skipped, and a component coded otherwise than the COD says was
// read as the COD says: the image failed to decode. A tile's own COD and QCD
// stand before the main header's COC and QCC (A.6), not behind them.
func TestJPXComponentCodingStyle(t *testing.T) {
	for _, c := range []struct {
		name, code string
		mayDiffer  [3]int
	}{
		{"levels, code-blocks and the wavelet", jpxCOC, [3]int{0, 0, 2}},
		{"precincts, and no level", jpxCOCPrecincts, [3]int{}},
		{"the tile's own", jpxCOCInTile, [3]int{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			px, ncomp, w, h, err := jpxDecode(jpxStream(t, c.code))
			if err != nil {
				t.Fatal(err)
			}
			if w != 19 || h != 11 || ncomp != 3 {
				t.Fatalf("%dx%d, %d components", w, h, ncomp)
			}
			for i, got := range px {
				x, y, k := i/3%w, i/3/w, i%3
				if d := int(got) - int(jpxSample(x, y, k)); d > c.mayDiffer[k] || d < -c.mayDiffer[k] {
					t.Fatalf("component %d at %d,%d is %d, want %d", k, x, y, got, jpxSample(x, y, k))
				}
			}
		})
	}
}

// Predictable termination is how the coder ends a pass and changes nothing
// read; it was refused, and 7 corpus images with it were left out. The
// other code-block styles are still refused.
func TestJPXCodeblockStyle(t *testing.T) {
	for _, c := range []struct {
		name    string
		style   byte
		coc, ok bool
	}{
		{"predictable termination", 0x10, false, true},
		{"the same, in a COC", 0x10, true, true},
		{"arithmetic-coding bypass", 0x01, false, false},
		{"termination on each pass", 0x04, false, false},
		{"vertically causal context", 0x08, false, false},
		{"vertically causal context, in a COC", 0x08, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := jpxStream(t, jpxCOC)
			marker := []byte{0xff, 0x52}
			at := 12 // the marker, Lcod, Scod, the order, layers, the transform, levels, code-blocks
			if c.coc {
				marker, at = []byte{0xff, 0x53, 0, 9, 2}, 9 // the third component's: Ccoc, Scoc
			}
			i := bytes.Index(b, marker)
			b[i+at] |= c.style
			px, _, _, _, err := jpxDecode(b)
			if !c.ok {
				if err == nil {
					t.Fatal("decoded")
				}
				return
			}
			want, _, _, _, _ := jpxDecode(jpxStream(t, jpxCOC))
			if err != nil || !bytes.Equal(px, want) {
				t.Fatalf("%v", err)
			}
		})
	}
}

// A sample of p bits stands for v/(2^p-1) of the colour range, as in any
// image of fewer than 8 bits. Its level was shifted by 128 and the sample
// left as it was: a flat grey.
func TestJPXFewerBits(t *testing.T) {
	for _, c := range []struct {
		name        string
		code        string
		bits, ncomp int
	}{
		{"one bit", jpxOneBit, 1, 1},
		{"two bits", jpxTwoBits, 2, 1},
		{"four bits", jpxFourBits, 4, 1},
		{"five bits, which 255 is no multiple of", jpxFiveBits, 5, 1},
		{"four bits of RGB, the colour transform", jpxFourBitsRGB, 4, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			px, ncomp, w, h, err := jpxDecode(jpxStream(t, c.code))
			if err != nil || w != 13 || h != 5 || ncomp != c.ncomp {
				t.Fatalf("%dx%d, %d components, %v", w, h, ncomp, err)
			}
			top := 1<<c.bits - 1
			for i, got := range px {
				x, y, k := i/ncomp%w, i/ncomp/w, i%ncomp
				v := int(jpxSample(x, y, k)) & top
				if want := byte(math.Round(float64(v) * 255 / float64(top))); got != want {
					t.Fatalf("component %d at %d,%d is %d, want %d (%d of %d)", k, x, y, got, want, v, top)
				}
			}
		})
	}

	// More bits are cut to 8.
	px, _, w, _, err := jpxDecode(jpxStream(t, jpxTwelveBits))
	if err != nil || len(px) != 13*5 {
		t.Fatalf("%d samples, %v", len(px), err)
	}
	for i, got := range px {
		if want := byte((int(jpxSample(i%w, i/w, 0)) + 1920) / 16); got != want {
			t.Fatalf("%d,%d is %d, want %d", i%w, i/w, got, want)
		}
	}
}

// A tile the codestream has no data for stays 0; the image keeps its size.
func TestJPXMissingTiles(t *testing.T) {
	b := jpxStream(t, jpxTiledRGB)
	sot := []byte{0xff, 0x90, 0, 10}
	second := bytes.Index(b, sot) + 4
	second += bytes.Index(b[second:], sot)
	px, _, w, h, err := jpxDecode(append(b[:second:second], 0xff, 0xd9))
	if err != nil || len(px) != w*h*3 {
		t.Fatalf("%dx%d, %d samples, %v", w, h, len(px), err)
	}
	for i, got := range px {
		want := byte(0)
		if x, y := i/3%w, i/3/w; x < 8 && y < 8 {
			want = jpxSample(x, y, i%3)
		}
		if got != want {
			t.Fatalf("sample %d is %d, want %d", i, got, want)
		}
	}
	first := bytes.Index(b, sot)
	if _, _, _, _, err := jpxDecode(append(b[:first:first], 0xff, 0xd9)); err == nil {
		t.Error("a codestream without tiles: no error")
	}
}

// The colour transform covers the first three of any number of components, and
// needs three of one size. Byte 8 of the COD segment turns it on.
func TestJPXColourTransform(t *testing.T) {
	on := func(code string) []byte {
		b := jpxStream(t, code)
		b[bytes.Index(b, []byte{0xff, 0x52})+8] = 1
		return b
	}
	px, _, _, _, err := jpxDecode(on(jpxRGBA))
	if err != nil || len(px) != 6*5*4 {
		t.Fatalf("%d samples, %v", len(px), err)
	}
	for i := 0; i < len(px); i += 4 {
		x, y := i/4%6, i/24
		// ISO/IEC 15444-1 G.2.2, the samples being the transformed ones.
		y0, y1, y2 := int(jpxSample(x, y, 0)), int(jpxSample(x, y, 1))-128, int(jpxSample(x, y, 2))-128
		g := y0 - (y1+y2)>>2
		for c, v := range []int{y2 + g, g, y1 + g, int(jpxSample(x, y, 3))} {
			if want := byte(min(max(v, 0), 255)); px[i+c] != want {
				t.Fatalf("component %d at %d,%d is %d, want %d", c, x, y, px[i+c], want)
			}
		}
	}
	px, _, _, _, err = jpxDecode(on(jpxOneTile))
	if err != nil || len(px) != 30 || px[7] != jpxSample(1, 1, 0) {
		t.Errorf("one component: %d samples, %v", len(px), err)
	}
	for c := 1; c < 3; c++ {
		b := on(jpxTiledRGB)
		b[43+3*c], b[44+3*c] = 2, 2
		px, _, _, _, err := jpxDecode(jpxEmptyTile(b))
		if err != nil || len(px) != 20*14*3 || px[0] != 128 || px[1] != 128 || px[2] != 128 {
			t.Errorf("component %d of another size: %d samples, %v", c, len(px), err)
		}
	}
}

// jpxEmptyTile is the codestream b with one tile-part, and no data in it.
func jpxEmptyTile(b []byte) []byte {
	sot := bytes.Index(b, []byte{0xff, 0x90, 0, 10})
	b = append(bytes.Clone(b[:sot]), 0xff, 0x90, 0, 10, 0, 0, 0, 0, 0, 14, 0, 1, 0xff, 0x93, 0xff, 0xd9)
	return b
}

// A component with a sampling step is spread over the reference grid.
func TestJPXSubsampledComponent(t *testing.T) {
	for _, step := range [][2]byte{{2, 2}, {1, 3}, {3, 1}} {
		b := jpxStream(t, jpxOneTile)
		sx, sy := int(step[0]), int(step[1])
		for _, at := range []int{8, 24} { // the image and its one tile
			b = jpxPut(jpxPut(b, at, uint32(6*sx)), at+4, uint32(5*sy))
		}
		b[43], b[44] = step[0], step[1]
		px, _, w, h, err := jpxDecode(b)
		if err != nil || w != 6*sx || h != 5*sy || len(px) != w*h {
			t.Fatalf("step %v: %dx%d, %d samples, %v", step, w, h, len(px), err)
		}
		for i, got := range px {
			if want := jpxSample(i%w/sx, i/w/sy, 0); got != want {
				t.Fatalf("step %v: %d,%d is %d, want %d", step, i%w, i/w, got, want)
			}
		}
	}

	// From 1,1 the first sample of a component with a step of 2 is at 2, of a
	// step of 3 at 3: what is before it takes its value.
	b := jpxStream(t, jpxAtOne)
	b[43], b[44] = 2, 3
	px, _, w, h, err := jpxDecode(jpxPut(jpxPut(jpxPut(jpxPut(b, 8, 13), 12, 16), 24, 13), 28, 16))
	if err != nil || w != 12 || h != 15 {
		t.Fatalf("%dx%d, %v", w, h, err)
	}
	for i, got := range px {
		x, y := i%w+1, i/w+1
		if want := jpxSample(max(x/2, 1)-1, max(y/3, 1)-1, 0); got != want {
			t.Fatalf("%d,%d is %d, want %d", x, y, got, want)
		}
	}

	// A tile between two samples of a component has none.
	for at := range 2 {
		b := jpxStream(t, jpxOneTile)
		b = jpxPut(jpxPut(jpxPut(b, 8+4*at, 2), 16+4*at, 1), 32+4*at, 1)
		b[43+at] = 2
		px, _, w, h, err := jpxDecode(jpxEmptyTile(b))
		if err != nil || w*h != 5+at || !bytes.Equal(px, make([]byte, w*h)) {
			t.Errorf("no samples along %d: %dx%d %v, %v", at, w, h, px, err)
		}
	}
}

// What follows the codestream markers of the last tile-part: its length may be
// 0, up to the end of the data, and bytes may lie after the end marker. The
// first sent the parser round for ever, the second lost the image.
func TestJPXEndOfCodestream(t *testing.T) {
	whole := jpxStream(t, jpxOddGray)
	last := bytes.LastIndex(whole, []byte{0xff, 0x90, 0, 10})
	psot := func(v uint32) []byte { return jpxPut(whole, last+6, v) }
	// Tile 8 again, with other data.
	again := jpxEmptyTile(whole)
	again = again[len(again)-16:]
	again[5] = 8
	for name, b := range map[string][]byte{
		"length 0":                  psot(0),
		"length 0, no end marker":   psot(0)[:len(whole)-2],
		"length past the end":       psot(0x7fffffff),
		"negative length":           psot(0xfffffff0),
		"bytes after the end":       append(bytes.Clone(whole), 0x10, 0x01),
		"the last tile begun again": append(bytes.Clone(whole[:len(whole)-2]), again...),
	} {
		t.Run(name, func(t *testing.T) {
			type result struct {
				px  []byte
				err error
			}
			done := make(chan result, 1)
			go func() {
				px, _, _, _, err := jpxDecode(b)
				done <- result{px, err}
			}()
			select {
			case r := <-done:
				if r.err != nil || len(r.px) != 17*11 {
					t.Fatalf("%d samples, %v", len(r.px), r.err)
				}
				for i, got := range r.px {
					if want := jpxSample(i%17, i/17, 0); got != want {
						t.Fatalf("sample %d is %d, want %d", i, got, want)
					}
				}
			case <-time.After(5 * time.Second):
				panic("jpxDecode does not return")
			}
		})
	}
	for _, v := range []uint32{3, 12} { // 12 is the place of the SOD marker
		done := make(chan error, 1)
		go func() {
			_, _, _, _, err := jpxDecode(psot(v))
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("a tile-part of %d bytes, shorter than its own header: no error", v)
			}
		case <-time.After(5 * time.Second):
			panic("jpxDecode does not return")
		}
	}

	// Cut short at any byte, length 0 reads what the true length reads: the
	// end marker is not taken for data.
	one := jpxStream(t, jpxOneTile)
	sot := bytes.Index(one, []byte{0xff, 0x90, 0, 10})
	for cut := sot + 14; cut <= len(one)-2; cut++ {
		b := append(bytes.Clone(one[:cut]), 0xff, 0xd9)
		want, _, _, _, wantErr := jpxDecode(jpxPut(b, sot+6, uint32(cut-sot)))
		got, _, _, _, err := jpxDecode(jpxPut(b, sot+6, 0))
		if (err == nil) != (wantErr == nil) || !bytes.Equal(got, want) {
			t.Errorf("cut to %d bytes: %v, %v; with the true length %v, %v", cut, got, err, want, wantErr)
		}
	}

	// A file cut after a packet keeps the length of the whole tile-part, and
	// shows what the packets it has give.
	const packet = 96
	want, _, _, _, err := jpxDecode(jpxPut(append(bytes.Clone(one[:packet]), 0xff, 0xd9), sot+6, uint32(packet-sot)))
	if err != nil {
		t.Fatal(err)
	}
	if got, _, _, _, err := jpxDecode(one[:packet:packet]); err != nil || !bytes.Equal(got, want) {
		t.Errorf("a file cut after a packet: %v, %v, want %v", got, err, want)
	}
}

// The header states the size of everything that is allocated.
func TestJPXHeaderIsChecked(t *testing.T) {
	defer func(v int) { maxImagePixels = v }(maxImagePixels)
	maxImagePixels = 1 << 16
	b := jpxStream(t, jpxOneTile)
	tiles := func(w, h, tw, th uint32) []byte {
		return jpxPut(jpxPut(jpxPut(jpxPut(b, 8, w), 12, h), 24, tw), 28, th)
	}
	comps := bytes.Clone(b)
	binary.BigEndian.PutUint16(comps[40:], 0)
	steps := func(x, y byte) []byte {
		c := bytes.Clone(b)
		c[43], c[44] = x, y
		return c
	}
	siz := b[2 : 4+int(b[4])<<8+int(b[5])]
	many := func(n int) []byte { // n components of 16,384 pixels
		head := bytes.Clone(tiles(128, 128, 128, 128)[:2+len(siz)])
		binary.BigEndian.PutUint16(head[4:], uint16(38+3*n))
		binary.BigEndian.PutUint16(head[40:], uint16(n))
		return jpxEmptyTile(append(append(head, bytes.Repeat([]byte{7, 1, 1}, n-1)...), b[2+len(siz):]...))
	}
	for name, b := range map[string][]byte{
		"no width":                     jpxPut(b, 8, 0),
		"no height":                    jpxPut(b, 12, 0),
		"negative width":               jpxPut(b, 8, 0x80000000),
		"over the limit":               tiles(257, 256, 257, 256),
		"far over the limit":           tiles(0x7fffffff, 0x7fffffff, 0x7fffffff, 0x7fffffff),
		"no components":                comps,
		"components over the limit":    many(17),
		"no tile width":                jpxPut(b, 24, 0),
		"no tile height":               jpxPut(b, 28, 0),
		"more tiles than can be named": tiles(256, 256, 1, 1),
		"image left of the tiles":      jpxPut(b, 32, 1),
		"image above the tiles":        jpxPut(b, 36, 1),
		"negative image offset":        jpxPut(b, 16, 0xffffffff),
		"negative tile offset":         jpxPut(b, 32, 0xffffffff),
		"negative tile offset down":    jpxPut(b, 36, 0xffffffff),
		"negative offsets":             jpxPut(jpxPut(b, 16, 0xffffffff), 32, 0xffffffff),
		"first tiles beside the image": jpxPut(jpxPut(b, 16, 5), 24, 5),
		"first tiles above the image":  jpxPut(jpxPut(b, 20, 4), 28, 4),
		"no horizontal sampling step":  steps(0, 1),
		"no vertical sampling step":    steps(1, 0),
		"two headers":                  append(append([]byte{0xff, 0x4f}, siz...), b[2:]...),
		"ten headers of 4,096 tiles":   append([]byte{0xff, 0x4f}, bytes.Repeat(tiles(256, 256, 4, 4)[2:2+len(siz)], 10)...),
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			n := allocatedDuring(func() { _, _, _, _, err = jpxDecode(b) })
			if err == nil {
				t.Error("no error")
			}
			if n > 1<<20 {
				t.Errorf("%d bytes were allocated", n)
			}
		})
	}
	if _, _, _, _, err := jpxDecode(b); err != nil {
		t.Errorf("the unchanged codestream: %v", err)
	}
	if px, _, _, _, err := jpxDecode(many(16)); err != nil || len(px) != 4<<16 {
		t.Errorf("as many samples as the limit allows: %d, %v", len(px), err)
	}
}

// grownImage extracts the one image of a page, under a mask of 12x10 pixels
// that lets its left half through.
func grownImage(t *testing.T, dict string, data []byte, stencil bool) image.Image {
	t.Helper()
	alpha, bits := make([]byte, 120), make([]byte, 20)
	for y := range 10 {
		for x := range 12 {
			if x < 6 {
				alpha[y*12+x] = 255
			} else {
				bits[y*2+x/8] |= 0x80 >> (x % 8)
			}
		}
	}
	key, mask := "/SMask", streamObject(grayImage+" /Width 12 /Height 10", alpha)
	if stencil {
		key, mask = "/Mask", streamObject("/Type /XObject /Subtype /Image /ImageMask true /BitsPerComponent 1 /Width 12 /Height 10", bits)
	}
	objs := pageWith("", "", "<< /XObject << /I 5 0 R >> >>", "q 100 0 0 100 0 0 cm /I Do Q")
	objs = append(objs, streamObject("/Type /XObject /Subtype /Image "+dict+" "+key+" 6 0 R", data), mask)
	d := openHardening(t, hardeningPDF(objs...))
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.RenderImage(RenderOptions{DPI: 72}); err != nil {
		t.Fatal(err)
	}
	images, err := p.ExtractImages()
	if err != nil || len(images) != 1 {
		t.Fatalf("%d images, %v", len(images), err)
	}
	m := decodedPNG(t, images[0])
	if images[0].Width != 12 || images[0].Height != 10 || m.Bounds() != image.Rect(0, 0, 12, 10) {
		t.Fatalf("%dx%d, the PNG is %v, want the size of the mask", images[0].Width, images[0].Height, m.Bounds())
	}
	return m
}

// An image brought to the grid of a larger mask was read by the size its
// dictionary states: one with fewer samples ended the process.
func TestShortImageUnderALargerMask(t *testing.T) {
	check := func(t *testing.T, m image.Image, want func(x, y int) color.Color, within int) {
		t.Helper()
		for y := range 10 {
			for x := range 12 {
				got := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
				if x >= 6 {
					if got.A != 0 {
						t.Fatalf("%d,%d is let through the mask", x, y)
					}
					continue
				}
				w := color.NRGBAModel.Convert(want(x, y)).(color.NRGBA)
				for _, d := range []int{int(got.R) - int(w.R), int(got.G) - int(w.G), int(got.B) - int(w.B), int(got.A) - int(w.A)} {
					if d > within || d < -within {
						t.Fatalf("%d,%d is %v, want %v", x, y, got, w)
					}
				}
			}
		}
	}

	// Raw samples for two rows of six and two pixels, and a part of the next.
	for _, c := range []struct {
		space string
		comps int
		first color.Color
	}{
		{"/DeviceGray", 1, color.Gray{Y: 200}},
		{"/DeviceRGB", 3, color.NRGBA{R: 200, G: 200, B: 200, A: 255}},
	} {
		data := bytes.Repeat([]byte{200}, 14*c.comps+c.comps/2)
		m := grownImage(t, fmt.Sprintf("/ColorSpace %s /BitsPerComponent 8 /Width 6 /Height 5", c.space), data, false)
		check(t, m, func(x, y int) color.Color {
			if y/2*6+x/2 < 14 {
				return c.first
			}
			return color.Black
		}, 0)
	}

	// A JPEG and a JPEG 2000 image are taken at their own size.
	var jpg bytes.Buffer
	halves := image.NewRGBA(image.Rect(0, 0, 8, 8))
	half := func(y int) color.Color {
		if y < 4 {
			return color.NRGBA{R: 160, G: 120, B: 90, A: 255}
		}
		return color.NRGBA{R: 90, G: 120, B: 160, A: 255}
	}
	for i := range 8 * 8 {
		halves.Set(i%8, i/8, half(i/8))
	}
	if err := jpeg.Encode(&jpg, halves, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	for _, stencil := range []bool{false, true} {
		dict := "/ColorSpace /DeviceRGB /BitsPerComponent 8 /Width 11 /Height 9 /Filter /DCTDecode"
		check(t, grownImage(t, dict, jpg.Bytes(), stencil), func(x, y int) color.Color { return half(y * 8 / 10) }, 4)
		dict = "/ColorSpace /DeviceGray /BitsPerComponent 8 /Width 9 /Height 40 /Filter /JPXDecode"
		check(t, grownImage(t, dict, jpxStream(t, jpxOneTile), stencil), func(x, y int) color.Color {
			return color.Gray{Y: jpxSample(x/2, y/2, 0)}
		}, 0)
	}
}

// A reversible coefficient whose lower bit-planes were not sent stands for the
// middle of the interval they leave, as OpenJPEG and MuPDF read it; its lower
// end made such an image differ by up to 70 levels (pdf-go-vvc3).
func TestJPXTruncatedReversibleData(t *testing.T) {
	px, ncomp, w, h, err := jpxDecode(jpxStream(t, jpxTruncated))
	if err != nil {
		t.Fatal(err)
	}
	want := jpxStream(t, jpxTruncatedOpenJPEG)
	if ncomp != 1 || w != 19 || h != 13 || len(px) != len(want) {
		t.Fatalf("%dx%d, %d components, %d samples", w, h, ncomp, len(px))
	}
	for i := range px {
		if d := int(px[i]) - int(want[i]); d > 1 || d < -1 {
			t.Fatalf("sample at %d,%d is %d, OpenJPEG's %d", i%w, i/w, px[i], want[i])
		}
	}
}

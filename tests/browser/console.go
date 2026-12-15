package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"model-relay/internal/relay"
)

// fixtureMessage mirrors one chat message role/content pair as forwarded by
// the gateway, so the journey can assert multi-turn context assembly upstream.
type fixtureMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// videoArtifactMP4Base64 is a real, decodable 4 s 160x120 AV1-in-MP4 video
// (10 fps, no audio track, +faststart) generated once with libsvtav1. It is a
// controlled, explicitly labelled test-upstream sample: the journey proves
// product playback behavior, never a real supplier integration. The sample is
// committed as a constant; tests never re-encode or download a replacement.
const videoArtifactMP4Base64 = `AAAAIGZ0eXBpc29tAAACAGlzb21hdjAxaXNvMm1wNDEAAAPqbW9vdgAAAGxtdmhkAAAAAAAAAAAAAAAAAAAD6AAAD6AAAQAAAQAA
AAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAgAA
AxV0cmFrAAAAXHRraGQAAAADAAAAAAAAAAAAAAABAAAAAAAAD6AAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAAA
AAAAAAAAAAAAAABAAAAAAKAAAAB4AAAAAAAkZWR0cwAAABxlbHN0AAAAAAAAAAEAAA+gAAAAAAABAAAAAAKNbWRpYQAAACBtZGhk
AAAAAAAAAAAAAAAAAAAoAAAAoABVxAAAAAAALWhkbHIAAAAAAAAAAHZpZGUAAAAAAAAAAAAAAABWaWRlb0hhbmRsZXIAAAACOG1p
bmYAAAAUdm1oZAAAAAEAAAAAAAAAAAAAACRkaW5mAAAAHGRyZWYAAAAAAAAAAQAAAAx1cmwgAAAAAQAAAfhzdGJsAAAArHN0c2QA
AAAAAAAAAQAAAJxhdjAxAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAAAAKAAeABIAAAASAAAAAAAAAABF0xhdmM2Mi4xMS4xMDAgbGli
c3Z0YXYxAAAAAAAAAAAAGP//AAAAGGF2MUOBAAwACgoAAAADtP9wC+ABAAAACmZpZWwBAAAAABBwYXNwAAAAAQAAAAEAAAAUYnRy
dAAAAAAAACtqAAAragAAABhzdHRzAAAAAAAAAAEAAAAoAAAEAAAAABRzdHNzAAAAAAAAAAEAAAABAAAANHNkdHAAAAAAIBgQGBAY
EBgQGBAYEBgQGBAYEBgQGBAYEBgQGBAYEBgQGBAYEBAQEAAAABxzdHNjAAAAAAAAAAEAAAABAAAAKAAAAAEAAAC0c3RzegAAAAAA
AAAAAAAAKAAACKgAAAOoAAAAAwAAABMAAAADAAAAKgAAAAMAAAATAAAAAwAAAKEAAAADAAAAEwAAAAMAAAApAAAAAwAAABMAAAAD
AAAFBgAAAAMAAAAUAAAAAwAAACoAAAADAAAAEwAAAAMAAACPAAAAAwAAABMAAAADAAAAKgAAAAMAAAATAAAAAwAAARsAAAADAAAA
EwAAAAMAAAB1AAAAAwAAABMAAAAUc3RjbwAAAAAAAAABAAAEGgAAAGF1ZHRhAAAAWW1ldGEAAAAAAAAAIWhkbHIAAAAAAAAAAG1k
aXJhcHBsAAAAAAAAAAAAAAAALGlsc3QAAAAkqXRvbwAAABxkYXRhAAAAAQAAAABMYXZmNjIuMy4xMDAAAAAIZnJlZQAAFb1tZGF0
CgoAAAADtP9xK+QBMpkREACJgIEECCBfvPgA2ZTLexSF923OVtwhxlomJce6zMKPjpUITYxTuEWIaIIDqljLATKLJFkZcnbnAAAA
AARZzMJJMUd916uYVTmKCt16ErjW+7UZF7/z7i9G1dIwKQAAImgNBZI8935oFw59ANMXtgvaGJ7Gruzi8ciS45gQG1GCC8OSm9Lq
AiT6GAxWzo3QzPO0cp6whB+y22sITzmkb1jE3RzVomVRCS/wczd/4eRZStv2JoafXrKTpiGffw1WTx0AAAC1WfBDHTERHz79dkyL
/Y7U1JMbKpVrBspUAY5qw8lNvcN3SFs3ZdCxjAqdeywH/GUYY2nHcHWQ1cuo52hk1InrYLFzEMXpepV9xsAuF/n72W2dlnjwBGYI
FBIrza1hIUBdiQiMMxa15iQc9S6cuhg16B3aA9Cri3g03GDP1PcQ6wYQo8EnQO1x/XZMbXiDHsMiRVxHR5PYUjF6zoTMZAqoXnPl
Z3cPzOm5Jyj//AgP5fHwbpC8A8KzLLuyv1G/3KyepRZL7wTXaNFjQO9kQBf3nlrq5erKAwwAABrCk4HWG/uGdn2Z0cFtJrF6bkQL
/gR5ScTV2T0Kc2/FVVcs9QeLb5OFlSV2TWaXNBwRCEwrLwQwai+nAWPJVZ8726EBR9M/aduffYuBSvScspJWnx9/neAEkFwA+qXo
HPTjbd//0Gdbmq2F3DtqTYhrIBLtL+XeXIKfcyi59mz6VMGnpig6Jg+BKmz3y08OAYzPV0AxvM6Iq/8HwTpBHURyQApwK46qe1TH
RzFaSA1obPcROf6udO4XOjOeNF7GikA82exejWyZiblMnlMmCLl1l3DWYf7sTZkFRgzfRe68mp8+aQYOmY9VTuBo3zYDJ7vCYCsI
zSQBuRT/lUAmbJuPxnKlcMN8Zc8Ij2de+JHEGYD6e49c23PXFZxMLvMrHZbxIBEStEle5Q79GVKaNGFopWmGu8867xttKpjRoGVI
raXfzAkYHTSVO+zjI9GFozBZspSQL/dSumU/nuKTtI/M0Cn0bstH9UH0Zjs8rAThwXk4brkiIx0gjdI0ZFe6AC9pZuocqGL/Zp9j
alzOLChOchvQ/3wsAqqsYGGotOzApZf4+u2e60LqlHhWdxXf5yVHW54NFb39NieCskDF1Z5R8kDU8BP04aKxyiQUyrI9IfbuZlPW
FHkiEpzVzC8p2HtwLYxgHPrFDXHQS4yLTP0EixycY7eKN+Vj0uWlldph+EzYLB82EOqxnvYswiW0+Akev0TpoTnrsrpBXLemIXE1
CnG2AhxsbGxsbGxsbGx/vJGwT6L8Zfd3jKH5AeNFG0gmZmcYZOgQ6+dEnfO9qw24vlm2Isr/CCuzCHS1rqAW6HFeue/ZrwTcNGrM
7cvdhIc5qdjD2NSk6dI5iZI9d9aVwfhmTNQovwK2T/4coeFjFrAqViWbVgwViQsgv/dURYLnHRnwj4y6LDVdMhc+vHGXaj7d1Xf4
j5a2pWMU+jEaw0M5PUZchLB3i6A7z+RZLrDvQxcBn2yAvrVt8fXvmGSbqAOQXfUsvqKanaqEzzyF7AQdX5njcaEIApcb2uxaFIbT
nKm+X5U5esR6DCZAAMjdMVMvTRGxDGCgPFxXwGYHJksEbbGICCeh0PHDG8rxVaytZhx5E4DpcUtZ/3ceG0LwCPqz6QCXMC4Z0Roi
OAs3BPC2JrSGVlF71TUbNkWu6uOlNy8l9hBAKzOOZ7LTCow8geputHJFxoNkPghqCvYf8vbrGV0w6jDY8oyMDS2a9ZyukMpTEN59
j+TV2+0+rn1Hl6foD9caqSado+GQ/Ze6wWUn3PjVvJpHU+4KX0l4n4UpGxXXPTrtX4s+pZCcSq70pf5syQfrLQg3dj/nXLxr00ww
9mnC/mgzo3nmOIvD5DQ73QUrXUPfrTP9ykveMvmhKYeW4J8msgG2dLxtNHewnwe4PrOxswH+1lGI7EeMVZgAuhKE7fJzcY+YmClk
ota+stnXUounLKSUvgrBsg4EVPZ3IeFcnvUH6wURskDYOQrS2OaOdKqUT/igdYoUs2rPF0f3NPyL24GWIzpUo1FdButjLwpNS2Un
4Nf4UUzxjkv+O5mFXnizInMrBMgPQKr3vEVcxPvEsH8xNm1ROZScPY4Xrl7otMyXGjFkHxJorTwT84AZyTVXFWHofwvs2pdNxT4c
VuTqpUWD2BgvbPFUQFsnMxhRoHcoR/6hEk7kTlAXr7LZCHPknO4ZxGM/TvxM5+rIXtdBKmbPmsH73CrSJ62PpUgdAsSc0JWNQ51e
3RpRcvE/ibLUybacAy3M585X48F4RpIh2mI13XDuKYNVN30vmhUYu/IqICV9llh45KZvsxoa3aYf5koeVWFSoQY6eTyCj+iXRTJo
s3b7AmoyZCjSOrG5wT2jq7f2904wOrApy1yau30tXYQjqG/mo0Sjv0BJqCX5ULTJ75PY0ju45+4k2ycDEuNlzNjLOTmS8RV2w0wG
GNrAAiWtb0h564N6eshu4HZx9rSblAHOfOYCU+FWv9g7+Uc40CEi+0f8YlmMvuxh74eNAPsnYB2Z6XFrL1QoFgPM1qAG+otPSEM4
BgoxWEHZiv6l/YH5t0aN/jamzLOruPd08P1ZFthmjyGcmUDzVok+Wu0ofcYuD9/E8r0kITvsZgpBJJJJJJJJLHA03r2vSO2rfBJV
D5aziv59eTh2nu+uSJCRdonJ/FfaAMZaK9IWolkaRE8UwkeYtK4/2TB7XOu49ZCN6sO+8YH4rjQ03usj7uPnpVI5cQY3upvgAAAC
VYkcKemuX5O2BVKbPlvYbug7juKnkuTXHgci6V0m74Ky6GqkvxaQD4d5aYIBWRMGZwh2aUgtGv5e95/ruudl4n/wwhk2btq6N1Eq
0W3KG3GsQGA13yqaDrZ51q30KGnlGQ5KQcwLTagYjhW7DTa3pPiXX+EysAQoEAAkkkk5HYEDDBhgn3jAAIxW7blEcCq6B5kVs6sM
cxyH87eJMD8Txv/zfd7n2QO7SfdMV47ayoz8qID7g8ZGlalzAoqcxqaFMKofcgZV6muJMR2TUgnXWJI3MGIKJW9x161r5+0q9ERw
OofE3p1BpWnGsIU5D7rh32LqFoxLDLSnQuX5OrHV7npJbS3QVjX/dZWf2QMNlSwn6m2oFOxXC37wIxEqvGZO4JGwGeskylkLp0Ne
inRHDEYJVPXIaRHMQwT6hkCJGm0tCNdn0b+OtXByI5VVZqsiTNxUL6+VlZ8NEBoHnwlmmIm5ECVVxZO3CTOmju7NdmgIahx7gDHz
OsmHAPS+aSUrneKG5Z0dYGqHXS8PQv4l10fStcPtAfWlip/lILXG2jC6Z30v9jntizqT8gMsPQMS+FX1fxdHBce+R3YibSaAR/91
IkxTecViluUGc29m8zATJcW5xAnIpyEEGwmL4B5aCHchpRqbXLr/Cs62muG6h3m+pdOqgzmlKLApBM1wNzehgfs2f3z8xEdota/f
ZvpU0ji3wtCMOZRDuXk4X89nkaRLLfiWist5/LoBlPM/RO16jrT/mQbdVFtAH3bkchhfuYq3gZX6BjHF8MWkjWbN3xPcC+oaghCd
NMQ/F5e7wTa1eD1NLPz3UFsvwhjRxjp8DBU6ucNyLoDmv3MQmJY7lYgq4dJXLA897vyjk5HjL4X3I5tpnjdI8u8mFfI2ok4zOc+I
X09+GDLpASgIAQSSABElwAAAj7xgAJAQ2Spvw+RTSVXxy+qnFNBVUP2TsAOK770ryvskUUHUBgwVZ72oJ1IrhsXvvkQmH+rttUtN
dmfv2NPRuUZGAfkk67N+e08glSEq9MVdQXjUsweOTjO0jCz1tEi1GU7Cmxh2ah/WfVThl3HuxFkC42/HOVqfNbWhgqq8vSlSad3x
JzbgImtjibqDdx5ShxAvFcrwLbfW4lSnYQFO0YBj+EsUKAfkeHJo53QCYrDmeXMCCnG64bFSh2x4E/QVqKpELwBfidc2eFdR88+3
VqRfPjxEYYlY+KTTtJhAMl4oBIQEkm2RKgAAAI+8YACWyHF+4FstKZp6Uejwk3RCA5qKyHAJ9HskUpHeZURi1f6h3mQWj3jlbbX6
k+HwPKhL1UqN7yB23nSCC3Ez7w9Y4uNCgVq0GfwrRNDCjiPQMhQoAogEkraRLkAAAI+8YACbQeQIQDIRMAMACSW2ImQAAAGfAMAA
tJgaAegyETAGABttbSJkAAAAgADAALSYGgHYMhUoBggLbW2RLkAAAEAAYACbQeQNe3AyETALABbbtiJkAAAAgADAAKw4GgHoMhEw
DgAbbNsiZAAAAIAAwACsOBoBuDJkKAwEBtsAESoAAACPvGAAlshxaKeP5UZQ/fRGId0BWY37ZQ3M1zrDC72obZRjxHTuGQa+dti7
//RbyK7nlV+RfL5w1gDiaHmkuf4oNWY7C7C/kYkK8cjs5lgPlex43rJRqRO1CDIlKAqIBtu2kS5AAABAAGAAnLLKKs9eZeyYNQXH
i+/TRDkACH59LzISMBMADbe2ImQAAACAAMAAs8WoGgHoMhEwFgAbbW0iZAAAAIAAwAC07BoB2DIUKA4IC20AES5AAACPvGAAnLQb
KEAyETAbABbbtiJkAAAAgADAALSYGgHoMhEwHgAbbAAiZAAAAIAAwAC0mBoBiDL9BCggAEAAADkdQQMMGGCfeMAAi51KuCSXd8H0
73W69ihJa8EhASa1EGcX7j7kIjnhraEWEQuPD4g4h+NZ9ZRsSN7zqZ+CcjcKmQAAAKtjLxxK0E6M7WUy0pcK6BZqufyueSJZGzlT
hdl6/JxOwrCj5EGDj/UzpiHoan2p9QZzh4xC6mTu9wucUfP1/UtbTyvNYN/bGQZrf/iX6Oy2MShVpHbTnfSgw23OqUdLckPPYXDU
NoA3DRB8oeuNkshqa3m+GeNg9VvIkGuV37U8QD3aKIVQlom4YVd5oevyoww+it0feQP9aUB2GCf7J/JeclY+UqLF2IsRJOx+i3+m
BpPRyqblRsCyO5om7cCTz6fbmJAEJ3W9AoGhZPLwoXjMYNSslRnrQ1FALroWWyrF/F3Pad93TbCS7Ky/87xEbBc04WutfhVsEBGd
tzk+ygEkwfEBJhNVRr2k4xaejusyhncXVDKC8mfkWJetRbBWZsjYqiZCZIwVYgfvKfYzvVSaPayS99coiARo9mKXpo/GmDV27Y3G
WWHWt2dBvI8pZkYHfwWCvRr/IlNCajkg6ppHIUAlL41A2jpwElq6Vzd8Qb7bOD/uF8sdj4SZGsnrtXUTBIF/tfn9aYsU39bfLXWk
AFQjzJVaq7UD0P4jwaORLFkiB1dl2KTXBRKc0oKWpC8Bymz4uvQ2PvKGyG6ReNFviYmg9cP6wbgp1p1PHt6L8o7AOtuWFTT6s5pE
999Sw2RzZQAACRipHlym0KZ659O8dzJtSzATus3ZN2pv0055s2hX0v1y/mJVSwooGEUxZLdkDwT8IeDwnJqWC6gnfDZof+/95LQU
NExsTAyV/px1PuAy7AMoGAIAACSRJYAAAEAAYACQgSISBLk1e/NUl8LlVmH6pXGk+HgOCWB7/uNr9pj5OrF0xfVL1ZsjRR+8YIL+
pRe3/QysjzUHXkw0+ahKsqfCFz89gifV0Semb2ncsFZuNRoAcvT1/f5a+93H1UGq9c1B83ShSGKupqhdac2uupnvNQ7YAAFKIN/H
JN9uABcP2ms61lpNVZtTGzSxTvtZhp9EPMHobdeP9ZPgUTA1jroCkonYI+eQ0D3kVT/yPpA33oDE+fNB3rJlMdM54calNA1rWIK4
lZr9H/O4Gg8R+a05V4Ssow5xHLJI/c8SxWWHCW+X+zyHCUaDUTDFsAle9LUhUUIqIb6J/It7NEawkRybHwfNok+3DP/m13McygV2
F1q3kAEK6n5UAFXu/6srd2pCFYTmFRVA5NXmnkdQow8w5YZP50ZS4B8f+o4YzOB7r6/V2vegJtxlKR6Tt/yC0PbzrefMwlvvbomQ
U/v9rblq86j1PNB7sYLVPQaEiOn5T6xvRRLob0B+8kv4kpaE3kpJIC9FuemAf0Pl5k2g/91l81YYOJhDWr6RRa02dSfFOrngyupC
0fRunyicCnE95aNnn7ycRNv7KdJ9q0LD6dO8xpRQulAi0v68e2mD2Z71eIIpVN0vjZBauzpQ4CQyZCgUhAAAkhEqAAAAj75gAJC6
pWgxmkC4RfrOnx15B+7lsc6ktmCyNA/+lFG06b1UuQX4liQF0P+ZcH+xqvJX603Yj9Nqg31IGtRnyOQoYAivb3lA9aepTTMzJGuJ
31H9RDTPGqEyHCgSiAAAtpEuQAAAj71gAJfY1SuGd+NKz51jk2wyETAjAAABtiJkAAAAgADAAK0UGgHoMhIwJgAbbW0iZAAAAIAA
wACsBbAaAdgyFSgWCAttkhEuQAAAgABgAJfeOSV4YDIRMCsAFtu2ImQAAACAAMAApJgaAegyETAuABttJCJkAAAAgADAAKSYGgHI
MmMoHAQJJCSRKgAAAI++YACQuQ6ym/LIqZWBFOPEPJHfJQwhOh/Xj+qJUC2uCplSv69o3oQNhPiSg1jTXE8GdMgdHU8vXHrNVTwe
Z7+ZueTOrfuAjFslAtN4wyoMqStbrKellGAyFSgaiAkktpEuQAAAgABgAJfOPb14YDIRMDMAEkm2ImQAAACAAMAApJgaAegyETA2
ABttbSJkAAAAgADAAKSYGgHYMhQoHggLbSSRLkAAAI+9YACXzj23MDISMDsAFtu2ImQAAACAAMAArE3QGgHoMhEwPgAbbEkiZAAA
AIAAwACtRBoBmDLwASgkAIJJJJElACCBBAj7xACKngVzTqJ4v0ALjHwqtkrPsd9J+bGcFs4qIsc5HccA/NtFDNSkpDrOUUkWoDSp
ejHONvEGULn96tyLa/uRdjBOxReX7IXvq8p8JSty02L4ZQMiYlrORB9pdNW2Wnb2MTsUi7c+67fGMoy6ecfl4jr+0L69bLWCMQaZ
+5Ycepe5BU/xwOQx8T7kjgY47na29zXsHRFSXqOw4IJpgXIyaJ0/QDx1Qzr82LzIhPjKVPg0iKr0ZGLiJFOM1tlVsiFU46VbIWQJ
tuW7WKrFBxynPAwkjxiv5p7b+JG24gitmSzisDITKCIBAklJES8AAACPvGAAkPi5yTIRMEMABJLbImQAAACAAMAAohwaAbgyETBG
AA22kiJkAAAAgADAAKIcGgGoMl4oJgAkkkkRLAAwwYYI+8QAgfejmCMywatUsnC9tkAa0cYnWcxz0i0wODhBe27C5RvyDrhZ602F
yUtKvzk5sOQQtVy9CI+IqH4Ek1gDh3kVdbBLN7eczczcoXSRPq4sMhMwSgIJJAAiZAAAAZ8AwACM33vsGgGIMhEwTgQAAAAiZAAA
AZ8AAAB/ng==`

// videoArtifactPayload is the decoded controlled sample served for every
// succeeded video task; the journey asserts byte identity against it.
var videoArtifactPayload = func() []byte {
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(videoArtifactMP4Base64), ""))
	if err != nil {
		panic(fmt.Sprintf("controlled video sample: %v", err))
	}
	return raw
}()

// speechAudioPayload is the fixed controlled MP3-shaped artifact (ID3 header)
// served for every successful synchronous speech synthesis.
const speechAudioPayload = "ID3\x04\x00\x00\x00\x00\x00\x00controlled-speech-mp3-bytes"

// speechSilenceMP3Base64 is a real, decodable 2 s silent 32 kHz mono MP3
// generated once with libmp3lame and committed as a test constant. The
// streamed fixture sends it in two pieces so the browser can start playback
// before the terminal SSE event; it contains no sensitive data.
const speechSilenceMP3Base64 = "SUQzBAAAAAAAIlRTU0UAAAAOAAADTGF2ZjYyLjMuMTAwAAAAAAAAAAAAAAD/+yjAAAAAAAAAAAAAAAAAAAAAAABJbmZvAAAADwAAADkAACDEAAkODhISFxcbHx8kJCgoLTExNTU6Oj5DQ0dHS0tQVFRYWF1dYWZmampubnN3d3x8gICEiYmNjZKSlpqan5+jo6isrLCwtbW5vr7CwsbGy8/P1NTY2Nzh4eXl6uru8vL39/v7/wAAAABMYXZjNjIuMTEAAAAAAAAAAAAAAAAkBEAAAAAAAAAgxHcYTeIAAAD/+xjEAAPAAAGkAAAAIAAANIAAAARMQU1FMy4xMDBVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEPYPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEewPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEuIPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVUxBTUUzLjEwMFVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVX/+xjEwgPAAAGkAAAAIAAANIAAAARVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVU="

// Controlled Ark Seedance 2.0 surface (design §9.2). It is an explicitly
// labelled test upstream: the journey proves product behavior, never a real
// supplier integration. Paths live under /ark/api/v3 so the same fixture
// process can serve both providers.
const (
	seedanceFixtureToken = "controlled-seedance-upstream"
	seedanceArtifactBase = "/ark/api/v3/artifact/"
	seedanceModel        = "doubao-seedance-2-0-260128"
)

// seedanceTask mirrors one controlled Ark task: the ordered query answers and
// the terminal outcomes the journey asserts (expired, failed).
type seedanceTask struct {
	states  []string
	expired bool
}

// seedanceFacts is the last create request, redacted to the facts the journey
// needs (model, content types/roles, parameter domain). Prompts and image
// bytes are never reported.
type seedanceFacts struct {
	Model         string   `json:"model"`
	Types         []string `json:"types"`
	Roles         []string `json:"roles"`
	HasImage      bool     `json:"has_image"`
	ImagePrefix   string   `json:"image_prefix"`
	Resolution    string   `json:"resolution"`
	Ratio         string   `json:"ratio"`
	Duration      any      `json:"duration"`
	GenerateAudio any      `json:"generate_audio"`
}

var (
	seedanceTasks   = map[string]*seedanceTask{}
	seedanceCreates atomic.Int64
	seedanceOrder   atomic.Int64
	seedanceLast    *seedanceFacts
)

// videoTask mirrors one controlled MiniMax v2 task: the ordered query answers
// advance deterministically (queued → running → succeeded) on each poll.
type videoTask struct {
	states    []string
	queryHits int
}

// turnLog keeps the most recent dispatched message arrays under a mutex; the
// /test/facts endpoint exposes them as a superset next to the dispatch count.
var (
	turnMutex       sync.Mutex
	turnLog         [][]fixtureMessage
	videoTasks      = map[string]*videoTask{}
	videoCreates    atomic.Int64
	videoOrder      atomic.Int64
	speechVoices    atomic.Int64
	speechSyntheses atomic.Int64
	// Asynchronous long-text speech fixture (explicitly a controlled test
	// upstream): one submission, a scripted state, and a product-owned download.
	speechAsyncSubmits   atomic.Int64
	speechAsyncQueries   atomic.Int64
	speechAsyncRetrieves atomic.Int64
	speechAsyncSuccess   atomic.Int64
	// Streamed speech fixture state: mode 0 gated normal, 1 stop/hold until the
	// client cancels, 2 truncated stream, 3 invalid hex. The gated mode withholds
	// the remaining frames and the terminal event until the journey confirms
	// actual browser playback and calls /test/speech-stream-release, so the
	// first-play assertion does not depend on a tuned delay.
	speechStreamMode        atomic.Int64
	speechStreamFirstChunk  atomic.Int64
	speechStreamFirstBytes  atomic.Int64
	speechStreamReleaseAt   atomic.Int64
	speechStreamTerminal    atomic.Int64
	speechStreamCancels     atomic.Int64
	speechStreamReleaseMu   sync.Mutex
	speechStreamReleaseGate chan struct{}
	// speechVoiceMode lets the journey toggle the controlled get_voice answer so
	// the voice failure/empty/retry states are exercised against the real
	// product handler: 0 success, 1 empty catalogue, 2 business rejection,
	// 3 HTTP failure.
	speechVoiceMode atomic.Int64
	// Voice-clone fixture (explicitly a controlled test upstream): uploads,
	// clone calls, preview downloads, voice deletion and sample-file cleanup are
	// counted so the journey can prove the product called the provider once per
	// stage and never retried an unknown outcome.
	speechCloneUploads atomic.Int64
	speechCloneCreates atomic.Int64
	speechCloneDeletes atomic.Int64
	speechCloneFiles   atomic.Int64
	speechCloneDemos   atomic.Int64
	// speechCloneDemoMode selects the controlled preview-download answer:
	// 0 = playable MP3, 1 = an HTTP failure. It is a fixture switch, never a
	// real supplier capability.
	speechCloneDemoMode atomic.Int64
	speechCloneMu       sync.Mutex
	speechCloneVoiceIDs []string
	// Voice-design fixture (explicitly a controlled test upstream): design
	// calls, read-only checks and deletions are counted separately from clone
	// and synthesis so the journey can prove each stage's call count.
	speechDesignCreates  atomic.Int64
	speechDesignChecks   atomic.Int64
	speechDesignDeletes  atomic.Int64
	speechDesignMu       sync.Mutex
	speechDesignVoiceIDs []string
)

const maxLoggedTurns = 20

// resetVideoFixture zeroes the shared fixture state between viewport
// journeys. One test process serves every width over one upstream, and the
// journey asserts absolute provider-create counts (AC-4.1), so each width
// must start from zero instead of inheriting the previous viewport's calls
// (the 1440 run read 4+1 creates and failed video_creates==1 in the fixed
// regression of 2026-12-01).
// controlledDesignTrial renders a one-second mono PCM WAV as lowercase hex. It
// is the trial_audio shape the design journey decodes; it is a fixture, not a
// real supplier response.
func controlledDesignTrial() string {
	const rate = 8000
	dataBytes := rate
	buffer := make([]byte, 44+dataBytes)
	copy(buffer[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buffer[4:8], uint32(36+dataBytes))
	copy(buffer[8:12], "WAVE")
	copy(buffer[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buffer[16:20], 16)
	binary.LittleEndian.PutUint16(buffer[20:22], 1)
	binary.LittleEndian.PutUint16(buffer[22:24], 1)
	binary.LittleEndian.PutUint32(buffer[24:28], rate)
	binary.LittleEndian.PutUint32(buffer[28:32], rate)
	binary.LittleEndian.PutUint16(buffer[32:34], 1)
	binary.LittleEndian.PutUint16(buffer[34:36], 8)
	copy(buffer[36:40], "data")
	binary.LittleEndian.PutUint32(buffer[40:44], uint32(dataBytes))
	for index := 44; index < len(buffer); index++ {
		buffer[index] = 0x80
	}
	return hex.EncodeToString(buffer)
}

func resetVideoFixture() {
	turnMutex.Lock()
	videoTasks = map[string]*videoTask{}
	seedanceTasks = map[string]*seedanceTask{}
	seedanceLast = nil
	turnMutex.Unlock()
	videoCreates.Store(0)
	videoOrder.Store(0)
	speechVoices.Store(0)
	speechSyntheses.Store(0)
	speechAsyncSubmits.Store(0)
	speechAsyncQueries.Store(0)
	speechAsyncRetrieves.Store(0)
	speechAsyncSuccess.Store(0)
	speechVoiceMode.Store(0)
	speechCloneUploads.Store(0)
	speechCloneCreates.Store(0)
	speechCloneDeletes.Store(0)
	speechCloneFiles.Store(0)
	speechCloneDemos.Store(0)
	speechCloneDemoMode.Store(0)
	speechCloneMu.Lock()
	speechCloneVoiceIDs = nil
	speechCloneMu.Unlock()
	speechDesignCreates.Store(0)
	speechDesignChecks.Store(0)
	speechDesignDeletes.Store(0)
	speechDesignMu.Lock()
	speechDesignVoiceIDs = nil
	speechDesignMu.Unlock()
	speechStreamMode.Store(0)
	speechStreamFirstChunk.Store(0)
	speechStreamFirstBytes.Store(0)
	speechStreamReleaseAt.Store(0)
	speechStreamTerminal.Store(0)
	speechStreamCancels.Store(0)
	speechStreamReleaseMu.Lock()
	speechStreamReleaseGate = make(chan struct{}, 32)
	speechStreamReleaseMu.Unlock()
	seedanceCreates.Store(0)
	seedanceOrder.Store(0)
}

func recordTurn(messages []fixtureMessage) {
	turnMutex.Lock()
	defer turnMutex.Unlock()
	copyMessages := append([]fixtureMessage(nil), messages...)
	turnLog = append(turnLog, copyMessages)
	if len(turnLog) > maxLoggedTurns {
		turnLog = turnLog[len(turnLog)-maxLoggedTurns:]
	}
}

func loggedTurns() [][]fixtureMessage {
	turnMutex.Lock()
	defer turnMutex.Unlock()
	return append([][]fixtureMessage(nil), turnLog...)
}

// videoCreate handles POST /v1/video_generation on the controlled fixture:
// a fixed task id per create, deterministic query progression, and rejection
// paths for the failure-mapping assertions.
func videoCreate(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input.Model == "" {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(400)
		fmt.Fprint(writer, `{"error":{"type":"bad_request_error","message":"invalid body (2013)","http_code":"400"}}`)
		return
	}
	prompt := ""
	for _, item := range input.Content {
		if item.Type == "text" && item.Text != "" {
			prompt = item.Text
		}
	}
	if prompt == "" {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(422)
		fmt.Fprint(writer, `{"error":{"type":"unprocessable_entity_error","message":"video description contains sensitive content (1026)","http_code":"422"}}`)
		return
	}
	if strings.HasPrefix(prompt, "controlled rejected") {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(422)
		fmt.Fprint(writer, `{"error":{"type":"unprocessable_entity_error","message":"video description contains sensitive content (1026)","http_code":"422"}}`)
		return
	}
	id := fmt.Sprintf("fixture-task-%d", videoOrder.Add(1))
	videoTasks[id] = &videoTask{states: []string{"queued", "running", "succeeded"}}
	writer.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(writer, `{"task_id":%q}`, id)
}

// videoQuery handles GET /v1/query/video_generation/{task_id}: each hit pops
// one deterministic answer; exhausted tasks keep answering their terminal
// state, and window-expired tasks answer the documented invalid task_id shell.
func videoQuery(writer http.ResponseWriter, request *http.Request, taskID string) {
	turnMutex.Lock()
	defer turnMutex.Unlock()
	task, ok := videoTasks[taskID]
	if !ok || strings.HasPrefix(taskID, "window-") {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(400)
		fmt.Fprint(writer, `{"type":"error","error":{"type":"bad_request_error","message":"invalid task_id: outside the 7 day window","http_code":"400"}}`)
		return
	}
	task.queryHits++
	state := "queued"
	if len(task.states) > 0 {
		state = task.states[0]
		task.states = task.states[1:]
	}
	writer.Header().Set("Content-Type", "application/json")
	payload := map[string]any{"status": state}
	if state == "succeeded" {
		payload["content"] = map[string]any{"url": "http://" + request.Host + "/v1/artifact/" + taskID}
		payload["usage"] = map[string]any{"total_seconds": 6}
	}
	json.NewEncoder(writer).Encode(payload)
}

// seedanceCreate handles POST /ark/api/v3/contents/generations/tasks on the
// controlled Ark fixture. It records only redacted request facts (model,
// content types/roles, parameter domain) and returns the documented id shell.
func seedanceCreate(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Model   string `json:"model"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Role     string `json:"role"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		} `json:"content"`
		Duration      any    `json:"duration"`
		Resolution    string `json:"resolution"`
		Ratio         string `json:"ratio"`
		GenerateAudio any    `json:"generate_audio"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input.Model == "" {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(400)
		fmt.Fprint(writer, `{"error":{"code":"InvalidParameter","message":"invalid body"}}`)
		return
	}
	prompt := ""
	facts := &seedanceFacts{Model: input.Model, Resolution: input.Resolution, Ratio: input.Ratio, Duration: input.Duration, GenerateAudio: input.GenerateAudio}
	for _, item := range input.Content {
		facts.Types = append(facts.Types, item.Type)
		if item.Role != "" {
			facts.Roles = append(facts.Roles, item.Role)
		}
		if item.Type == "text" && item.Text != "" {
			prompt = item.Text
		}
		if item.Type == "image_url" && item.ImageURL.URL != "" {
			facts.HasImage = true
			if comma := strings.Index(item.ImageURL.URL, ","); comma > 0 {
				facts.ImagePrefix = item.ImageURL.URL[:comma+1]
			}
		}
	}
	turnMutex.Lock()
	seedanceLast = facts
	turnMutex.Unlock()
	answer := func(status int, payload string) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		fmt.Fprint(writer, payload)
	}
	if strings.HasPrefix(prompt, "controlled seedance denied") {
		answer(403, `{"error":{"code":"AccessDenied","message":"model is not open for this account"}}`)
		return
	}
	if strings.HasPrefix(prompt, "controlled seedance rejected") {
		answer(422, `{"error":{"code":"ContentRiskDetected","message":"sensitive content"}}`)
		return
	}
	turnMutex.Lock()
	id := fmt.Sprintf("fixture-ark-%d", seedanceOrder.Add(1))
	seedanceTasks[id] = &seedanceTask{states: []string{"queued", "running", "succeeded"}, expired: strings.Contains(prompt, "controlled seedance expired")}
	turnMutex.Unlock()
	answer(200, fmt.Sprintf(`{"id":%q}`, id))
}

// seedanceQuery handles GET /ark/api/v3/contents/generations/tasks/{id}.
func seedanceQuery(writer http.ResponseWriter, request *http.Request, taskID string) {
	turnMutex.Lock()
	defer turnMutex.Unlock()
	task, ok := seedanceTasks[taskID]
	if !ok {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(404)
		fmt.Fprint(writer, `{"error":{"code":"NotFound","message":"task not found"}}`)
		return
	}
	if task.expired {
		json.NewEncoder(writer).Encode(map[string]any{"status": "expired"})
		return
	}
	state := "queued"
	if len(task.states) > 0 {
		state = task.states[0]
		task.states = task.states[1:]
	}
	payload := map[string]any{"status": state}
	if state == "succeeded" {
		payload["content"] = map[string]any{"video_url": "http://" + request.Host + seedanceArtifactBase + taskID}
		payload["usage"] = map[string]any{"total_tokens": 4321}
	}
	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(payload)
}

// speechFrameLength computes one MPEG audio frame length from its header.
func speechFrameLength(raw []byte, offset int) int {
	bitrates := []int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	samplerates := []int{44100, 48000, 32000}
	version := (raw[offset+1] >> 3) & 3
	bitrate := bitrates[(raw[offset+2]>>4)&0xf]
	rate := samplerates[(raw[offset+2]>>2)&3]
	if bitrate == 0 || rate == 0 {
		return 0
	}
	padding := int((raw[offset+2] >> 1) & 1)
	if version == 3 {
		return 144*bitrate*1000/rate + padding
	}
	return 72*bitrate*1000/rate + padding
}

// speechStreamAudio repeats whole MPEG frames from the committed silent MP3 to
// produce about 43 seconds of decodable audio: enough buffered audio for
// Chromium to start playing while the gated terminal is still withheld, without
// committing a large blob.
func speechStreamAudio() []byte {
	raw, _ := base64.StdEncoding.DecodeString(speechSilenceMP3Base64)
	start := 0
	if len(raw) >= 10 && string(raw[:3]) == "ID3" {
		start = 10 + (int(raw[6])<<21 | int(raw[7])<<14 | int(raw[8])<<7 | int(raw[9]))
	}
	frames := [][]byte{}
	for offset := start; offset+4 <= len(raw); {
		if raw[offset] != 0xff || raw[offset+1]&0xe0 != 0xe0 {
			break
		}
		length := speechFrameLength(raw, offset)
		if length <= 0 || offset+length > len(raw) {
			break
		}
		frames = append(frames, raw[offset:offset+length])
		offset += length
	}
	if len(frames) < 2 {
		return raw
	}
	audio := make([]byte, 0, 144*1200)
	for index := 0; index < 1200; index++ {
		audio = append(audio, frames[1+index%(len(frames)-1)]...)
	}
	return audio
}

// currentSpeechReleaseGate returns the channel a gated stream waits on.
func currentSpeechReleaseGate() chan struct{} {
	speechStreamReleaseMu.Lock()
	defer speechStreamReleaseMu.Unlock()
	return speechStreamReleaseGate
}

// drainSpeechReleaseGate discards tokens left by an earlier generation so each
// streamed response consumes exactly the release issued for it.
func drainSpeechReleaseGate() {
	gate := currentSpeechReleaseGate()
	for {
		select {
		case <-gate:
		default:
			return
		}
	}
}

// releaseSpeechTerminal lets the current gated stream send its remaining frames
// and terminal event.
func releaseSpeechTerminal() bool {
	select {
	case currentSpeechReleaseGate() <- struct{}{}:
		return true
	default:
		return false
	}
}

// speechStreamResponse is the controlled SSE answer for `stream:true`. It always
// writes the first decodable segment immediately and records its timestamp and
// byte count. The remaining frames and the terminal event are withheld until the
// journey has observed actual browser playback and explicitly releases them
// (mode 0), so the first-play assertion is causal rather than delay-tuned. Mode 1
// holds until the client cancels (stop path), mode 2 truncates and mode 3 is an
// invalid hex event. The terminal event repeats the aggregated audio so the
// journey can prove the product never doubles it. All checkpoints are exposed
// through /test/facts.
func speechStreamResponse(writer http.ResponseWriter, request *http.Request, text string) {
	audio := speechStreamAudio()
	// Most frames go out immediately so the browser decoder has enough buffered
	// audio to start; the remaining frames and the terminal event follow after
	// the delay. The frames come from a real silent MP3 and are repeated as
	// whole frames, so the stream stays decodable.
	boundary := len(audio) * 4 / 5
	first, second := audio[:boundary], audio[boundary:]
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-store")
	flusher, _ := writer.(http.Flusher)
	emit := func(status int, chunk []byte, tail string) {
		fmt.Fprintf(writer, "data: {\"base_resp\":{\"status_code\":0},\"data\":{\"audio\":%q,\"status\":%d},\"trace_id\":\"controlled-trace\"%s}\n\n", hex.EncodeToString(chunk), status, tail)
		if flusher != nil {
			flusher.Flush()
		}
	}
	mode := speechStreamMode.Load()
	gate := currentSpeechReleaseGate()
	emit(1, first, "")
	speechStreamFirstChunk.Store(time.Now().UnixMilli())
	speechStreamFirstBytes.Store(int64(len(first)))
	if flusher != nil {
		flusher.Flush()
	}
	if mode == 2 {
		return // truncated: no terminal event, the response body just ends
	}
	if mode == 3 {
		fmt.Fprint(writer, "data: {\"base_resp\":{\"status_code\":0},\"data\":{\"audio\":\"zz\",\"status\":1}}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		return
	}
	if mode == 1 {
		// Stop path: hold the terminal until the client cancels the upstream.
		<-request.Context().Done()
		speechStreamCancels.Add(1)
		return
	}
	// Gated path: the terminal is withheld until the journey has confirmed
	// actual playback and released it. The product's 30s event-idle timeout is
	// the only bound; a stuck release fails the test instead of passing early.
	select {
	case <-gate:
	case <-time.After(20 * time.Second):
		return
	case <-request.Context().Done():
		speechStreamCancels.Add(1)
		return
	}
	emit(1, second, "")
	aggregated := append(append([]byte{}, first...), second...)
	characters := len([]rune(text))
	emit(2, aggregated, fmt.Sprintf(",\"extra_info\":{\"audio_format\":\"mp3\",\"usage_characters\":%d}", characters))
	speechStreamTerminal.Store(time.Now().UnixMilli())
}

// consoleJourney runs one isolated installation per viewport. The database is
// created and reopened by the shipped binary with an explicit SQLITE_PATH; the
// UI is served by the same production handler and SQLite store in-process so
// the controlled loopback upstream stays inside a test Policy, exactly as the
// product contract states ("受控 loopback 只存在于测试 Policy"). The controlled
// upstream is an isolated test fixture, not evidence of a real supplier
// integration.
func consoleJourney() error {
	return consoleJourneyAtWidth(0)
}

// consoleJourneyAtWidth runs the same isolated installation journey. A zero
// width covers all supported viewports; a specific width reruns only that
// viewport for the host browser recheck gate.
func consoleJourneyAtWidth(width int) error {
	binary := filepath.Join("bin", "model-relay")
	if _, err := os.Stat(binary); err != nil {
		return fmt.Errorf("console journey requires make build: %w", err)
	}
	upstreamListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("console controlled upstream listener unavailable: %w", err)
	}
	var dispatched atomic.Int64
	// interruptSeen alternates the controlled interruption in pairs: within
	// each viewport journey the first dispatch whose first message is the
	// interrupt input ends the connection without usage or [DONE] (the gateway
	// treats that as stream_interrupted) and its resend succeeds, so the same
	// fixture process serves every width deterministically.
	var interruptSeen atomic.Int64
	upstream := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		path := request.URL.Path
		// Artifact links are pre-signed by both providers (no Authorization
		// header); every other fixture route requires its own controlled bearer.
		if request.Method == "GET" && strings.HasPrefix(path, "/v1/artifact/") {
			if request.Header.Get("Authorization") != "" {
				writer.WriteHeader(401)
				return
			}
			writer.Header().Set("Content-Type", "video/mp4")
			writer.Write(videoArtifactPayload)
			return
		}
		if request.Method == "GET" && strings.HasPrefix(path, seedanceArtifactBase) {
			if request.Header.Get("Authorization") != "" {
				writer.WriteHeader(401)
				return
			}
			writer.Header().Set("Content-Type", "video/mp4")
			writer.Write(videoArtifactPayload)
			return
		}
		if request.Method == "GET" && path == "/v1/clone-demo" {
			// The provider preview URL is pre-signed: no credential is sent.
			if request.Header.Get("Authorization") != "" {
				writer.WriteHeader(401)
				return
			}
			speechCloneDemos.Add(1)
			if speechCloneDemoMode.Load() == 1 {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(503)
				fmt.Fprint(writer, `{"base_resp":{"status_code":1000,"status_msg":"controlled preview unavailable"}}`)
				return
			}
			writer.Header().Set("Content-Type", "audio/mpeg")
			fmt.Fprint(writer, speechAudioPayload)
			return
		}
		if request.Method == "GET" && path == "/v1/async-artifact" {
			// A supplier download link is pre-signed: the product sends no
			// provider credential for it.
			if request.Header.Get("Authorization") != "" {
				writer.WriteHeader(401)
				return
			}
			writer.Header().Set("Content-Type", "audio/mpeg")
			fmt.Fprint(writer, speechAudioPayload)
			return
		}
		if strings.HasPrefix(path, "/ark/api/v3/") {
			if request.Header.Get("Authorization") != "Bearer "+seedanceFixtureToken {
				writer.WriteHeader(401)
				return
			}
			if request.Method == "POST" && strings.HasSuffix(path, "/contents/generations/tasks") {
				seedanceCreates.Add(1)
				seedanceCreate(writer, request)
				return
			}
			if request.Method == "GET" && strings.Contains(path, "/contents/generations/tasks/") {
				seedanceQuery(writer, request, path[strings.LastIndex(path, "/")+1:])
				return
			}
			writer.WriteHeader(404)
			return
		}
		if request.Header.Get("Authorization") != "Bearer controlled-console-upstream" {
			writer.WriteHeader(401)
			return
		}
		if request.Method == "GET" && path == "/test/video-artifact" {
			// Read-only fixture hash source: the journey compares the stored
			// artifact bytes with this explicit controlled sample instead of
			// duplicating the byte constant in JavaScript.
			writer.Header().Set("Content-Type", "video/mp4")
			writer.Write(videoArtifactPayload)
			return
		}
		if request.Method == "GET" && path == "/test/facts" {
			turnMutex.Lock()
			last := seedanceLast
			turnMutex.Unlock()
			writer.Header().Set("Content-Type", "application/json")
			json.NewEncoder(writer).Encode(map[string]any{"dispatches": dispatched.Load(), "turns": loggedTurns(), "video_creates": videoCreates.Load(), "speech_voices": speechVoices.Load(), "speech_syntheses": speechSyntheses.Load(), "speech_stream_first_chunk_ms": speechStreamFirstChunk.Load(), "speech_stream_first_chunk_bytes": speechStreamFirstBytes.Load(), "speech_stream_release_ms": speechStreamReleaseAt.Load(), "speech_stream_terminal_ms": speechStreamTerminal.Load(), "speech_stream_cancels": speechStreamCancels.Load(), "speech_async_submits": speechAsyncSubmits.Load(), "speech_async_queries": speechAsyncQueries.Load(), "speech_async_retrieves": speechAsyncRetrieves.Load(), "speech_clone_uploads": speechCloneUploads.Load(), "speech_clone_creates": speechCloneCreates.Load(), "speech_clone_deletes": speechCloneDeletes.Load(), "speech_clone_files": speechCloneFiles.Load(), "speech_clone_demos": speechCloneDemos.Load(), "speech_design_creates": speechDesignCreates.Load(), "speech_design_checks": speechDesignChecks.Load(), "speech_design_deletes": speechDesignDeletes.Load(), "seedance_creates": seedanceCreates.Load(), "seedance_last": last})
			return
		}
		if request.Method == "POST" && request.URL.Path == "/test/speech-stream-mode" {
			var body struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(request.Body).Decode(&body)
			switch body.Mode {
			case "stop":
				speechStreamMode.Store(1)
			case "truncated":
				speechStreamMode.Store(2)
			case "bad_hex":
				speechStreamMode.Store(3)
			default:
				speechStreamMode.Store(0)
			}
			// A new generation starts from a clean gate; each gated streamed
			// response consumes exactly one explicit release.
			drainSpeechReleaseGate()
			speechStreamReleaseAt.Store(0)
			writer.Header().Set("Content-Type", "application/json")
			json.NewEncoder(writer).Encode(map[string]any{"mode": body.Mode})
			return
		}
		if request.Method == "POST" && request.URL.Path == "/test/speech-stream-release" {
			speechStreamReleaseAt.Store(time.Now().UnixMilli())
			accepted := releaseSpeechTerminal()
			writer.Header().Set("Content-Type", "application/json")
			json.NewEncoder(writer).Encode(map[string]any{"released": accepted})
			return
		}
		if request.Method == "POST" && request.URL.Path == "/test/speech-voice-mode" {
			var body struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(request.Body).Decode(&body)
			switch body.Mode {
			case "empty":
				speechVoiceMode.Store(1)
			case "rejected":
				speechVoiceMode.Store(2)
			case "http":
				speechVoiceMode.Store(3)
			default:
				speechVoiceMode.Store(0)
			}
			writer.Header().Set("Content-Type", "application/json")
			json.NewEncoder(writer).Encode(map[string]any{"mode": body.Mode})
			return
		}
		if request.Method == "POST" && request.URL.Path == "/test/speech-clone-demo-mode" {
			var body struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(request.Body).Decode(&body)
			if body.Mode == "fail" {
				speechCloneDemoMode.Store(1)
			} else {
				speechCloneDemoMode.Store(0)
			}
			writer.Header().Set("Content-Type", "application/json")
			json.NewEncoder(writer).Encode(map[string]any{"mode": body.Mode})
			return
		}
		if request.Method == "POST" && request.URL.Path == "/test/speech-async-mode" {
			var body struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(request.Body).Decode(&body)
			if body.Mode == "success" {
				speechAsyncSuccess.Store(1)
			} else {
				speechAsyncSuccess.Store(0)
			}
			writer.Header().Set("Content-Type", "application/json")
			json.NewEncoder(writer).Encode(map[string]any{"mode": body.Mode})
			return
		}
		if request.Method == "GET" && request.URL.Path == "/v1/models" {
			writer.Header().Set("Content-Type", "application/json")
			// A controlled listing for the import journey: an already-routed
			// model (dedupe), a long but legal alias, legal `._-` characters,
			// and a remote ID whose default alias needs editing. This fixture is
			// an isolated test upstream, not a real supplier.
			fmt.Fprint(writer, `{"object":"list","data":[
				{"id":"controlled-model","object":"model"},
				{"id":"controlled-embedding-very-long-name-abcdefghijklmnopqrstuvwxyz-0123456789-ABCDEFGHIJKLMNOPQRSTUVWXYZ","object":"model"},
				{"id":"controlled.embedding_v2-alpha","object":"model"},
				{"id":"vendor/model:beta-1","object":"model"}
			]}`)
			return
		}
		if strings.HasPrefix(request.URL.Path, "/v1/query/video_generation/") {
			videoQuery(writer, request, strings.TrimPrefix(request.URL.Path, "/v1/query/video_generation/"))
			return
		}
		if request.Method == "POST" && request.URL.Path == "/v1/video_generation" {
			videoCreates.Add(1)
			videoCreate(writer, request)
			return
		}
		// Controlled MiniMax speech surface (explicitly a test upstream).
		if request.Method == "POST" && request.URL.Path == "/v1/get_voice" {
			speechVoices.Add(1)
			writer.Header().Set("Content-Type", "application/json")
			var query struct {
				VoiceType string `json:"voice_type"`
			}
			_ = json.NewDecoder(request.Body).Decode(&query)
			if query.VoiceType == "voice_cloning" {
				speechCloneMu.Lock()
				voices := make([]map[string]any, 0, len(speechCloneVoiceIDs))
				for _, id := range speechCloneVoiceIDs {
					voices = append(voices, map[string]any{"voice_id": id, "voice_name": "专属音色"})
				}
				speechCloneMu.Unlock()
				json.NewEncoder(writer).Encode(map[string]any{"base_resp": map[string]any{"status_code": 0, "status_msg": "success"}, "voice_cloning": voices})
				return
			}
			switch speechVoiceMode.Load() {
			case 1:
				fmt.Fprint(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"system_voice":[]}`)
			case 2:
				fmt.Fprint(writer, `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`)
			case 3:
				writer.WriteHeader(500)
				fmt.Fprint(writer, `{"base_resp":{"status_code":1000,"status_msg":"server unavailable"}}`)
			default:
				fmt.Fprint(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"system_voice":[{"voice_id":"male-qn-qingse","voice_name":"青涩青年音色"},{"voice_id":"female-shaonv","voice_name":"少女音色"}]}`)
			}
			return
		}
		// Controlled voice-clone surface (explicitly a test upstream, not a real
		// supplier). Only the documented fields are read; the sample body is
		// discarded and never logged.
		if request.Method == "POST" && request.URL.Path == "/v1/files/upload" {
			speechCloneUploads.Add(1)
			_ = request.ParseMultipartForm(1 << 20)
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"file":{"file_id":7001,"bytes":80044,"purpose":"voice_clone"}}`)
			return
		}
		if request.Method == "POST" && request.URL.Path == "/v1/voice_clone" {
			speechCloneCreates.Add(1)
			var input struct {
				FileID  int    `json:"file_id"`
				VoiceID string `json:"voice_id"`
				Text    string `json:"text"`
			}
			_ = json.NewDecoder(request.Body).Decode(&input)
			speechCloneMu.Lock()
			speechCloneVoiceIDs = append(speechCloneVoiceIDs, input.VoiceID)
			speechCloneMu.Unlock()
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"demo_audio":%q,"trace_id":"controlled-clone-trace","extra_info":{"usage_characters":%d}}`, "http://"+request.Host+"/v1/clone-demo", len([]rune(input.Text)))
			return
		}
		if request.Method == "POST" && request.URL.Path == "/v1/delete_voice" {
			var input struct {
				VoiceType string `json:"voice_type"`
			}
			_ = json.NewDecoder(request.Body).Decode(&input)
			writer.Header().Set("Content-Type", "application/json")
			if input.VoiceType == "voice_generation" {
				speechDesignDeletes.Add(1)
			} else {
				speechCloneDeletes.Add(1)
			}
			fmt.Fprint(writer, `{"base_resp":{"status_code":0,"status_msg":"success"}}`)
			return
		}
		if request.Method == "POST" && request.URL.Path == "/v1/files/delete" {
			speechCloneFiles.Add(1)
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"file_id":7001}`)
			return
		}
		if request.Method == "POST" && request.URL.Path == "/v1/voice_design" {
			count := speechDesignCreates.Add(1)
			var input struct {
				Prompt      string `json:"prompt"`
				PreviewText string `json:"preview_text"`
			}
			_ = json.NewDecoder(request.Body).Decode(&input)
			voiceID := fmt.Sprintf("design-voice-%d", count)
			speechDesignMu.Lock()
			speechDesignVoiceIDs = append(speechDesignVoiceIDs, voiceID)
			speechDesignMu.Unlock()
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"voice_id":%q,"trial_audio":%q,"trace_id":"controlled-design-trace","extra_info":{"usage_characters":%d}}`, voiceID, controlledDesignTrial(), len([]rune(input.PreviewText)))
			return
		}
		if request.Method == "POST" && request.URL.Path == "/v1/t2a_v2" {
			speechSyntheses.Add(1)
			var input struct {
				Text   string `json:"text"`
				Stream bool   `json:"stream"`
			}
			_ = json.NewDecoder(request.Body).Decode(&input)
			if strings.Contains(input.Text, "controlled speech rejected") {
				writer.Header().Set("Content-Type", "application/json")
				fmt.Fprint(writer, `{"base_resp":{"status_code":1026,"status_msg":"sensitive content"},"trace_id":"controlled-trace"}`)
				return
			}
			if input.Stream {
				speechStreamResponse(writer, request, input.Text)
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			characters := len([]rune(input.Text))
			fmt.Fprintf(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"data":{"audio":%q,"status":2},"trace_id":"controlled-trace","extra_info":{"audio_format":"mp3","usage_characters":%d}}`, hex.EncodeToString([]byte(speechAudioPayload)), characters)
			return
		}
		if request.Method == "POST" && request.URL.Path == "/v1/t2a_async_v2" {
			speechAsyncSubmits.Add(1)
			var input struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(request.Body).Decode(&input)
			writer.Header().Set("Content-Type", "application/json")
			if strings.Contains(input.Text, "controlled async rejected") {
				fmt.Fprint(writer, `{"base_resp":{"status_code":1026,"status_msg":"sensitive content"},"trace_id":"controlled-async-trace"}`)
				return
			}
			fmt.Fprint(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"task_id":"controlled-async-task","trace_id":"controlled-async-trace"}`)
			return
		}
		if request.Method == "GET" && request.URL.Path == "/v1/query/t2a_async_query_v2" {
			speechAsyncQueries.Add(1)
			writer.Header().Set("Content-Type", "application/json")
			if speechAsyncSuccess.Load() == 1 {
				fmt.Fprint(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"status":"Success","file_id":"controlled-async-file","trace_id":"controlled-async-trace","extra_info":{"usage_characters":4}}`)
				return
			}
			fmt.Fprint(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"status":"Processing","trace_id":"controlled-async-trace"}`)
			return
		}
		if request.Method == "GET" && request.URL.Path == "/v1/files/retrieve_content" {
			speechAsyncRetrieves.Add(1)
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(writer, `{"base_resp":{"status_code":0,"status_msg":"success"},"file":{"download_url":%q}}`, "http://"+request.Host+"/v1/async-artifact")
			return
		}
		if request.Method != "POST" || request.URL.Path != "/v1/chat/completions" {
			writer.WriteHeader(404)
			return
		}
		var input struct {
			Stream   bool             `json:"stream"`
			Messages []fixtureMessage `json:"messages"`
		}
		if json.NewDecoder(request.Body).Decode(&input) != nil {
			writer.WriteHeader(400)
			return
		}
		dispatched.Add(1)
		recordTurn(input.Messages)
		if len(input.Messages) > 0 && (input.Messages[0].Content == "controlled double normal" || input.Messages[0].Content == "controlled double SSE") {
			select {
			case <-time.After(350 * time.Millisecond):
			case <-request.Context().Done():
				return
			}
		}
		if input.Stream {
			writer.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"controlled SSE response\"}}]}\r\n\r\n")
			writer.(http.Flusher).Flush()
			if len(input.Messages) > 0 && input.Messages[0].Content == "controlled interrupt input" && interruptSeen.Add(1)%2 == 1 {
				return
			}
			if len(input.Messages) > 0 && input.Messages[0].Content == "controlled cancel input" {
				select {
				case <-request.Context().Done():
					return
				case <-time.After(15 * time.Second):
					return
				}
			}
			fmt.Fprint(writer, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\r\n\r\ndata: [DONE]\r\n\r\n")
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"id":"controlled-response","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"controlled upstream response"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
	})}
	go upstream.Serve(upstreamListener)
	defer upstream.Close()
	upstreamAddress := "http://" + upstreamListener.Addr().String() + "/v1"

	widths := consoleWidths[:]
	if width != 0 {
		widths = []int{width}
	}
	for _, width := range widths {
		resetVideoFixture()
		root, err := os.MkdirTemp("", fmt.Sprintf("relay-console-%d-", width))
		if err != nil {
			return err
		}
		installErr := func() error {
			defer os.RemoveAll(root)
			database := filepath.Join(root, "relay.db")
			keyFile := filepath.Join(root, "relay.key")
			environment := append(os.Environ(), "SQLITE_PATH="+database)
			initCommand := exec.Command(binary, "init", "--key-file", keyFile)
			initCommand.Env = environment
			output, err := initCommand.CombinedOutput()
			if err != nil {
				return fmt.Errorf("console init %d: %w %s", width, err, output)
			}
			password := strings.TrimSpace(strings.TrimPrefix(string(output), "Administrator password (shown once): "))
			if password == "" || strings.HasPrefix(password, "Administrator") {
				return fmt.Errorf("console init %d did not print a one-time password", width)
			}
			start := func() (*exec.Cmd, string, error) {
				command := exec.Command(binary, "serve", "--key-file", keyFile, "--listen", "127.0.0.1:0")
				command.Env = environment
				stdout, err := command.StdoutPipe()
				if err != nil {
					return nil, "", err
				}
				command.Stderr = os.Stderr
				if err = command.Start(); err != nil {
					return nil, "", err
				}
				ready := make(chan string, 1)
				go func() {
					scanner := bufio.NewScanner(stdout)
					for scanner.Scan() {
						line := scanner.Text()
						if strings.HasPrefix(line, "Model Relay listening on ") {
							ready <- strings.TrimSuffix(strings.TrimPrefix(line, "Model Relay listening on "), "/admin/")
							return
						}
					}
					ready <- ""
				}()
				select {
				case address := <-ready:
					if address == "" {
						return nil, "", fmt.Errorf("console serve %d did not become ready", width)
					}
					return command, address, nil
				case <-time.After(20 * time.Second):
					return nil, "", fmt.Errorf("console serve %d startup deadline exceeded", width)
				}
			}
			stop := func(command *exec.Cmd) error {
				if err := command.Process.Signal(syscall.SIGTERM); err != nil {
					return err
				}
				finished := make(chan error, 1)
				go func() { finished <- command.Wait() }()
				select {
				case err := <-finished:
					return err
				case <-time.After(15 * time.Second):
					command.Process.Kill()
					return fmt.Errorf("console serve %d stop deadline exceeded", width)
				}
			}
			location, err := relay.ResolveLocation("data", keyFile, database, false)
			if err != nil {
				return fmt.Errorf("console location %d: %w", width, err)
			}
			ui, err := startConsoleUI(location, upstreamListener.Addr().String())
			if err != nil {
				return fmt.Errorf("console UI %d: %w", width, err)
			}
			fmt.Fprintf(os.Stdout, "BROWSER_CONSOLE_SETUP width=%d schema=%d sqlite=custom serve=in-process-production-handler policy=controlled-loopback video_poll=1s\n", width, relay.CurrentSchema)
			journey := exec.Command("node", "tests/browser/console.mjs")
			journey.Env = append(os.Environ(),
				"RELAY_CONSOLE_ORIGIN="+ui.origin,
				"RELAY_CONSOLE_PASSWORD="+password,
				"RELAY_CONSOLE_UPSTREAM="+upstreamAddress,
				"RELAY_CONSOLE_WIDTH="+fmt.Sprint(width),
				"RELAY_CONSOLE_SEED_TOKEN="+ui.seedToken,
			)
			journey.Stdout = os.Stdout
			journey.Stderr = os.Stderr
			runErr := journey.Run()
			closeErr := ui.stop()
			if runErr != nil {
				return fmt.Errorf("console journey %d: %w", width, runErr)
			}
			if closeErr != nil {
				return fmt.Errorf("console close %d: %w", width, closeErr)
			}
			// Restart the same installation and prove persisted facts survive.
			restarted, restartedOrigin, err := start()
			if err != nil {
				return err
			}
			if err = verifyConsolePersistence(restartedOrigin, password); err != nil {
				return fmt.Errorf("console restart %d: %w", width, err)
			}
			if err = stop(restarted); err != nil {
				return fmt.Errorf("console restart stop %d: %w", width, err)
			}
			return nil
		}()
		if installErr != nil {
			return installErr
		}
		fmt.Fprintf(os.Stdout, "BROWSER_CONSOLE width=%d result=passed provider=controlled_http_not_supplier\n", width)
	}
	return nil
}

// consoleUI is an in-process production handler over an isolated SQLite
// installation. Only the policy differs from `serve`: the controlled loopback
// fixture is admitted through TestAuthority, which the product deliberately
// keeps out of operator configuration. The binary still creates and reopens the
// database, and the restart readback below runs the real `serve` subcommand.
type consoleUI struct {
	origin    string
	seedToken string
	stop      func() error
}

// usageFixtureAliases is the number of distinct aliases the usage fixture
// writes, sized above the table's 25-row group so the journey can page. One
// alias is a second history entry of the first stable model, so 27 requests
// produce 26 stable-identity groups.
const usageFixtureAliases = 26

// seedUsageFixture writes one isolated tenant into the journey's own temp
// SQLite: 26 stable model identity groups (including a renamed/re-aliased
// model, two distinct identities sharing a display name, a disabled model, a
// deleted model and an explicit unknown group), a boundary-inclusive window,
// every fee state and one amount above 2^53. Every product request row carries
// its request-time identity snapshot; the journey never depends on migration
// guessing. It is harness data preparation, not a product write path.
func seedUsageFixture(store *relay.Store) (string, error) {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	token := hex.EncodeToString(suffix)
	tenantID := "usage-fixture-" + token
	keyID := "usage-fixture-key-" + token
	digest := make([]byte, 32)
	if _, err := rand.Read(digest); err != nil {
		return "", err
	}
	modelID := func(index int) string {
		return fmt.Sprintf("mdl_%s%08x", token[:16], index)
	}
	// Aliases are unique per seeded tenant so a journey can seed more than one
	// isolated tenant into the same installation to prove tenant isolation.
	alias := func(index int) string {
		return fmt.Sprintf("usage-alias-%s-%02d", token, index)
	}
	type fixtureRequest struct {
		index       int
		id          string
		alias       string
		modelID     any
		displayName any
		state       string
		at          string
		pending     int64
		reserved    int64
		fee, cost   int64
	}
	// Index 1 and the extra history request below share modelID(1); index 23
	// keeps a snapshot for a model row that does not exist (deleted/missing);
	// index 24 has no identity at all (unknown); index 25 belongs to a disabled
	// model; index 26 carries the amount above 2^53 outside the closed window.
	planned := []fixtureRequest{
		{index: 0, id: fmt.Sprintf("usage-fixture-%s-history", token), alias: alias(1) + "-legacy", modelID: modelID(1), displayName: "显示模型 01 旧名", state: "success", at: "2026-09-01T12:00:00Z"},
	}
	for index := 1; index <= usageFixtureAliases; index++ {
		at := "2026-09-01T12:00:00Z"
		if index == 1 {
			at = "2026-09-01T00:00:00Z"
		}
		if index == usageFixtureAliases {
			at = "2026-09-02T00:00:00Z"
		}
		state := "success"
		if index == 23 || index == 24 {
			state = "rejected"
		}
		entry := fixtureRequest{
			index:   index,
			id:      fmt.Sprintf("usage-fixture-%s-%02d", token, index),
			alias:   alias(index),
			modelID: modelID(index),
			state:   state,
			at:      at,
		}
		entry.displayName = fmt.Sprintf("显示模型 %02d", index)
		if index == 22 {
			// Same display name as index 21, different stable identity.
			entry.displayName = "显示模型 21"
		}
		if index == 23 {
			// Snapshot of a model that no longer exists.
			entry.displayName = "已删除模型"
		}
		if index == 24 {
			entry.modelID, entry.displayName = nil, nil
		}
		if index == 25 {
			entry.displayName = "停用模型"
		}
		if index == usageFixtureAliases {
			entry.displayName = "大额模型"
		}
		if index == 25 {
			entry.pending, entry.reserved = 1, 777
		}
		switch {
		case index <= 21:
			entry.fee, entry.cost = int64(1000+index-1), int64(100+index-1)
		case index == usageFixtureAliases:
			entry.fee, entry.cost = 9007199254740993, 1
		}
		planned = append(planned, entry)
	}
	transaction, err := store.DB.Begin()
	if err != nil {
		return "", err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("INSERT INTO tenants(id,name,active,created) VALUES(?,?,1,?)", tenantID, "用量夹具租户", "2026-09-01T00:00:00Z"); err != nil {
		return "", err
	}
	if _, err := transaction.Exec("INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES(?,?,?,?,1,?)", keyID, "usage fixture key", digest, "usage-fixture", "2026-09-01T00:00:00Z"); err != nil {
		return "", err
	}
	if _, err := transaction.Exec("INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES(?,?,'tests',NULL,0,1,0)", keyID, tenantID); err != nil {
		return "", err
	}
	// Current model rows for every identity except the deleted and unknown
	// cases. Alias equals the request alias so known groups keep an exact
	// public key; display names carry the controlled same-name pair.
	for index := 1; index <= usageFixtureAliases; index++ {
		if index == 23 || index == 24 {
			continue
		}
		displayName := fmt.Sprintf("显示模型 %02d", index)
		if index == 22 {
			displayName = "显示模型 21"
		}
		if index == 25 {
			displayName = "停用模型"
		}
		if index == usageFixtureAliases {
			displayName = "大额模型"
		}
		enabled := 1
		if index == 25 {
			enabled = 0
		}
		if _, err := transaction.Exec("INSERT INTO models(alias,enabled,revision,model_id,display_name) VALUES(?,?,1,?,?)", alias(index), enabled, modelID(index), displayName); err != nil {
			return "", err
		}
	}
	for _, entry := range planned {
		requestID := entry.id
		if _, err := transaction.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,upstream_status,duration_ms,prompt_tokens,completion_tokens,total_tokens,model_id,model_display_name) VALUES(?,?,?,?,'controlled',0,1,?,'',200,10,1,1,2,?,?)", requestID, entry.at, keyID, entry.alias, entry.state, entry.modelID, entry.displayName); err != nil {
			return "", err
		}
		if entry.state == "rejected" {
			continue
		}
		if entry.state == "rejected" {
			continue
		}
		if _, err := transaction.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending) VALUES(?,?,?,'2026-09',?,'2026-09-01T12:00:00Z',0,0,?,?)", requestID, tenantID, keyID, entry.at, entry.reserved, entry.pending); err != nil {
			return "", err
		}
		if entry.fee != 0 || entry.cost != 0 {
			if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence) VALUES(?,?,1,1,'2026-09',1,1,?,?,'controlled','controlled')", requestID+"-charge", requestID, entry.cost, entry.fee); err != nil {
				return "", err
			}
		}
	}
	if err := transaction.Commit(); err != nil {
		return "", err
	}
	return tenantID, nil
}

// usageKeyFixtureRow is the published shape of one seeded key row. It matches
// the usage?group_by=key item contract so the browser journey can compare the
// rendered table and summary with the prepared facts instead of hardcoding
// derived amounts.
type usageKeyFixtureRow struct {
	KeyID              string `json:"key_id"`
	Name               string `json:"name"`
	KeyStatus          string `json:"key_status"`
	Requests           int64  `json:"requests"`
	FeeMicroUSD        string `json:"fee_micro_usd"`
	CostMicroUSD       string `json:"cost_micro_usd"`
	ReservedMicroUSD   string `json:"reserved_micro_usd"`
	Pending            int64  `json:"pending"`
	ConfirmedRequests  int64  `json:"confirmed_requests"`
	PendingRequests    int64  `json:"pending_requests"`
	NotChargedRequests int64  `json:"not_charged_requests"`
	ZeroFeeRequests    int64  `json:"zero_fee_requests"`
}

type usageKeyFixture struct {
	Tenant       string               `json:"tenant"`
	TenantName   string               `json:"tenant_name"`
	Rows         []usageKeyFixtureRow `json:"rows"`
	Totals       map[string]any       `json:"totals"`
	MissingKeyID string               `json:"missing_key_id"`
	Unknown      map[string]any       `json:"unknown"`
}

type usageKeyFxAdmission struct {
	pending     int64
	feeReserved int64
}

type usageKeyFxCharge struct {
	fee  int64
	cost int64
}

// seedUsageKeysFixture writes one isolated tenant with 33 configured Key rows
// (more than the 25-row table page) plus a non-empty missing-configuration Key
// ID and unknown attribution history. It covers same-name distinct keys,
// rotation history under one stable Key ID, disabled/revoked/expired history,
// pending/not-charged/real-zero/confirmed states and an amount above 2^53. Only
// harness data preparation; it never calls a supplier or touches product
// write paths.
func seedUsageKeysFixture(store *relay.Store) (usageKeyFixture, error) {
	result := usageKeyFixture{}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return result, err
	}
	token := hex.EncodeToString(suffix)
	tenantID := "usage-keys-fixture-" + token
	tenantName := "按Key夹具租户"
	prefix := "usage-keys-key-" + token
	result.Tenant = tenantID
	result.TenantName = tenantName
	transaction, err := store.DB.Begin()
	if err != nil {
		return result, err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("INSERT INTO tenants(id,name,active,created) VALUES(?,?,1,?)", tenantID, tenantName, "2026-09-01T00:00:00Z"); err != nil {
		return result, err
	}
	randomBytes := func() ([]byte, error) {
		value := make([]byte, 32)
		_, err := rand.Read(value)
		return value, err
	}
	insertKey := func(id, name string, enabled, revoked int, expires any, generations []map[string]any) error {
		digest, err := randomBytes()
		if err != nil {
			return err
		}
		if _, err := transaction.Exec("INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES(?,?,?,?,?,?)", id, name, digest, "fixture-hint", enabled, "2026-09-01T00:00:00Z"); err != nil {
			return err
		}
		if _, err := transaction.Exec("INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES(?,?,'tests',?,?,1,0)", id, tenantID, expires, revoked); err != nil {
			return err
		}
		for index, generation := range generations {
			genDigest, err := randomBytes()
			if err != nil {
				return err
			}
			if _, err := transaction.Exec("INSERT INTO key_generations(id,key_id,digest,hint,created,expires,retired) VALUES(?,?,?,?,?,?,?)",
				fmt.Sprintf("%s-gen-%d", id, index+1), id, genDigest, "fixture-gen", fmt.Sprintf("2026-08-0%dT00:00:00Z", index+1), generation["expires"], generation["retired"]); err != nil {
				return err
			}
		}
		return nil
	}
	insertRequest := func(keyID any, id, state, at string, admission *usageKeyFxAdmission, charges []usageKeyFxCharge) error {
		if _, err := transaction.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,upstream_status,duration_ms,prompt_tokens,completion_tokens,total_tokens) VALUES(?,?,?,'governed','controlled',0,1,?,'',200,10,1,1,2)", id, at, keyID, state); err != nil {
			return err
		}
		if admission == nil {
			return nil
		}
		key := keyID.(string)
		if _, err := transaction.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending) VALUES(?,?,?,'2026-09',?,'2026-09-01T12:00:00Z',0,0,?,?)",
			id, tenantID, key, at, admission.feeReserved, admission.pending); err != nil {
			return err
		}
		for index, charge := range charges {
			if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence) VALUES(?,?,1,1,'2026-09',1,1,?,?,'controlled','controlled')",
				fmt.Sprintf("%s-charge-%d", id, index), id, charge.cost, charge.fee); err != nil {
				return err
			}
		}
		return nil
	}
	var totalRequests, totalFee, totalCost, totalReserved, totalPending, totalConfirmed, totalPendingRequests, totalNotCharged, totalZero int64
	appendRow := func(row usageKeyFixtureRow) {
		row.FeeMicroUSD = fmt.Sprint(textInt64(row.FeeMicroUSD))
		row.CostMicroUSD = fmt.Sprint(textInt64(row.CostMicroUSD))
		row.ReservedMicroUSD = fmt.Sprint(textInt64(row.ReservedMicroUSD))
		result.Rows = append(result.Rows, row)
		totalRequests += row.Requests
		totalFee += textInt64(row.FeeMicroUSD)
		totalCost += textInt64(row.CostMicroUSD)
		totalReserved += textInt64(row.ReservedMicroUSD)
		totalPending += row.Pending
		totalConfirmed += row.ConfirmedRequests
		totalPendingRequests += row.PendingRequests
		totalNotCharged += row.NotChargedRequests
		totalZero += row.ZeroFeeRequests
	}
	// Same-name distinct keys.
	for _, spec := range []struct {
		suffix string
		fee    int64
		cost   int64
	}{
		{"same-a", 100, 10},
		{"same-b", 200, 20},
	} {
		id := prefix + "-" + spec.suffix
		if err := insertKey(id, "同名应用", 1, 0, nil, []map[string]any{{"retired": 0}}); err != nil {
			return result, err
		}
		if err := insertRequest(id, id+"-req", "success", "2026-09-01T00:00:00Z", &usageKeyFxAdmission{}, []usageKeyFxCharge{{fee: spec.fee, cost: spec.cost}}); err != nil {
			return result, err
		}
		appendRow(usageKeyFixtureRow{KeyID: id, Name: "同名应用", KeyStatus: "active", Requests: 1,
			FeeMicroUSD: fmt.Sprint(spec.fee), CostMicroUSD: fmt.Sprint(spec.cost), ReservedMicroUSD: "0",
			ConfirmedRequests: 1})
	}
	// Rotation history: same stable Key ID, old retired generation and new
	// in-grace generation, before and after requests fold into one row.
	rotatedID := prefix + "-rotated"
	if err := insertKey(rotatedID, "轮换应用", 1, 0, nil, []map[string]any{
		{"retired": 1},
		{"retired": 0, "expires": "2099-01-01T00:00:00Z"},
	}); err != nil {
		return result, err
	}
	for index, spec := range []struct {
		id, at string
		fee    int64
		cost   int64
	}{
		{rotatedID + "-before", "2026-09-01T01:00:00Z", 300, 30},
		{rotatedID + "-after", "2026-09-01T02:00:00Z", 400, 40},
	} {
		if err := insertRequest(rotatedID, spec.id, "success", spec.at, &usageKeyFxAdmission{}, []usageKeyFxCharge{{fee: spec.fee, cost: spec.cost}}); err != nil {
			return result, err
		}
		_ = index
	}
	appendRow(usageKeyFixtureRow{KeyID: rotatedID, Name: "轮换应用", KeyStatus: "rotation_grace", Requests: 2,
		FeeMicroUSD: "700", CostMicroUSD: "70", ReservedMicroUSD: "0", ConfirmedRequests: 2})
	// Disabled, revoked and expired keys keep their history in distinct rows.
	for _, spec := range []struct {
		suffix, name, status string
		enabled, revoked     int
		expires              any
		fee, cost            int64
	}{
		{"disabled", "停用应用", "disabled", 0, 0, nil, 50, 5},
		{"revoked", "撤销应用", "revoked", 1, 1, nil, 60, 6},
		{"expired", "过期应用", "expired", 1, 0, "2000-01-01T00:00:00Z", 70, 7},
	} {
		id := prefix + "-" + spec.suffix
		if err := insertKey(id, spec.name, spec.enabled, spec.revoked, spec.expires, []map[string]any{{"retired": 0}}); err != nil {
			return result, err
		}
		if err := insertRequest(id, id+"-req", "success", "2026-09-01T00:00:00Z", &usageKeyFxAdmission{}, []usageKeyFxCharge{{fee: spec.fee, cost: spec.cost}}); err != nil {
			return result, err
		}
		appendRow(usageKeyFixtureRow{KeyID: id, Name: spec.name, KeyStatus: spec.status, Requests: 1,
			FeeMicroUSD: fmt.Sprint(spec.fee), CostMicroUSD: fmt.Sprint(spec.cost), ReservedMicroUSD: "0",
			ConfirmedRequests: 1})
	}
	// Pending request with conservative reservation plus a rejected uncharged
	// request: pending, not-charged and true zero stay distinguishable.
	pendingID := prefix + "-pending"
	if err := insertKey(pendingID, "待确认应用", 1, 0, nil, []map[string]any{{"retired": 0}}); err != nil {
		return result, err
	}
	if err := insertRequest(pendingID, pendingID+"-req", "success", "2026-09-01T00:00:00Z",
		&usageKeyFxAdmission{pending: 1, feeReserved: 777}, []usageKeyFxCharge{{fee: 13, cost: 2}}); err != nil {
		return result, err
	}
	if err := insertRequest(pendingID, pendingID+"-rejected", "rejected", "2026-09-01T00:00:00Z", nil, nil); err != nil {
		return result, err
	}
	appendRow(usageKeyFixtureRow{KeyID: pendingID, Name: "待确认应用", KeyStatus: "active", Requests: 2,
		FeeMicroUSD: "13", CostMicroUSD: "2", ReservedMicroUSD: "777", Pending: 1, PendingRequests: 1,
		NotChargedRequests: 1, ZeroFeeRequests: 1})
	// Confirmed real zero.
	zeroID := prefix + "-zero"
	if err := insertKey(zeroID, "零费用应用", 1, 0, nil, []map[string]any{{"retired": 0}}); err != nil {
		return result, err
	}
	if err := insertRequest(zeroID, zeroID+"-req", "success", "2026-09-01T00:00:00Z", &usageKeyFxAdmission{}, nil); err != nil {
		return result, err
	}
	appendRow(usageKeyFixtureRow{KeyID: zeroID, Name: "零费用应用", KeyStatus: "active", Requests: 1,
		FeeMicroUSD: "0", CostMicroUSD: "0", ReservedMicroUSD: "0", ConfirmedRequests: 1, ZeroFeeRequests: 1})
	// Amount above 2^53 stays exact.
	bigID := prefix + "-big"
	if err := insertKey(bigID, "大额应用", 1, 0, nil, []map[string]any{{"retired": 0}}); err != nil {
		return result, err
	}
	if err := insertRequest(bigID, bigID+"-req", "success", "2026-09-01T00:00:00Z", &usageKeyFxAdmission{}, []usageKeyFxCharge{{fee: 9007199254740993, cost: 1}}); err != nil {
		return result, err
	}
	appendRow(usageKeyFixtureRow{KeyID: bigID, Name: "大额应用", KeyStatus: "active", Requests: 1,
		FeeMicroUSD: "9007199254740993", CostMicroUSD: "1", ReservedMicroUSD: "0", ConfirmedRequests: 1})
	// Batch rows bring the table above one page of 25 rows for paging/search.
	for index := 1; index <= 24; index++ {
		id := fmt.Sprintf("%s-batch-%02d", prefix, index)
		name := fmt.Sprintf("批量应用 %02d", index)
		fee := int64(1000 + index)
		cost := int64(index)
		if err := insertKey(id, name, 1, 0, nil, []map[string]any{{"retired": 0}}); err != nil {
			return result, err
		}
		if err := insertRequest(id, id+"-req", "success", "2026-09-01T00:00:00Z", &usageKeyFxAdmission{}, []usageKeyFxCharge{{fee: fee, cost: cost}}); err != nil {
			return result, err
		}
		appendRow(usageKeyFixtureRow{KeyID: id, Name: name, KeyStatus: "active", Requests: 1,
			FeeMicroUSD: fmt.Sprint(fee), CostMicroUSD: fmt.Sprint(cost), ReservedMicroUSD: "0", ConfirmedRequests: 1})
	}
	// Non-empty Key ID whose configuration rows are absent: visible only in
	// the platform all-tenant view through the existing visibility join.
	missingID := prefix + "-missing"
	if err := insertRequest(missingID, missingID+"-req", "success", "2026-09-01T00:00:00Z", nil, nil); err != nil {
		return result, err
	}
	result.MissingKeyID = missingID
	// Unknown attribution: NULL Key ID is pending (success without admission)
	// or not-charged (rejected), never guessed.
	if err := insertRequest(nil, prefix+"-unknown-pending", "success", "2026-09-01T00:00:00Z", nil, nil); err != nil {
		return result, err
	}
	if err := insertRequest(nil, prefix+"-unknown-rejected", "rejected", "2026-09-01T00:00:00Z", nil, nil); err != nil {
		return result, err
	}
	result.Unknown = map[string]any{
		"requests":             int64(2),
		"fee_micro_usd":        "0",
		"cost_micro_usd":       "0",
		"reserved_micro_usd":   "0",
		"pending":              int64(0),
		"confirmed_requests":   int64(0),
		"pending_requests":     int64(1),
		"not_charged_requests": int64(1),
		"zero_fee_requests":    int64(1),
	}
	result.Totals = map[string]any{
		"requests":             totalRequests,
		"fee_micro_usd":        fmt.Sprint(totalFee),
		"cost_micro_usd":       fmt.Sprint(totalCost),
		"reserved_micro_usd":   fmt.Sprint(totalReserved),
		"pending":              totalPending,
		"confirmed_requests":   totalConfirmed,
		"pending_requests":     totalPendingRequests,
		"not_charged_requests": totalNotCharged,
		"zero_fee_requests":    totalZero,
	}
	if err := transaction.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

func textInt64(value string) int64 {
	var parsed int64
	fmt.Sscan(value, &parsed)
	return parsed
}

func openConsoleHandler(location relay.Location, authority, testAuthority string) (http.Handler, func() error, error) {
	return openConsoleHandlerWithSeed(location, authority, testAuthority, "")
}

// openConsoleHandlerWithSeed mounts a harness-only fixture writer in front of
// the production handler. The route exists only in this test binary, requires
// the per-run random capability token, and writes to the same isolated temp
// SQLite the journey already owns. It is not a product endpoint and never ships
// in cmd/model-relay.
func openConsoleHandlerWithSeed(location relay.Location, authority, testAuthority, seedToken string) (http.Handler, func() error, error) {
	store, err := relay.OpenAt(location)
	if err != nil {
		return nil, nil, fmt.Errorf("open SQLITE_PATH installation: %w", err)
	}
	if store.Schema != relay.CurrentSchema {
		store.Close()
		return nil, nil, fmt.Errorf("installation schema %d is not %d", store.Schema, relay.CurrentSchema)
	}
	// The startup component owns the private sample directory; this harness
	// prepares it the same way serve does.
	cloneTemp := filepath.Join(location.DataDir, "speech-clone-tmp")
	if err := os.MkdirAll(cloneTemp, 0700); err != nil {
		store.Close()
		return nil, nil, err
	}
	server := relay.New(store, relay.Config{
		Authority: authority,
		Version:   "console-controlled-verification",
		Policy:    relay.Policy{TestAuthority: testAuthority},
		// The journey still exercises the real poll worker; only the cadence
		// is accelerated so three deterministic transitions complete in
		// seconds instead of the production 10-second ticks.
		VideoPollInterval:       time.Second,
		SpeechAsyncPollInterval: time.Second,
		SpeechCloneInterval:     500 * time.Millisecond,
		SpeechCloneTempDir:      cloneTemp,
	})
	var handler http.Handler = server
	if seedToken != "" {
		production := handler
		handler = http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.Method != http.MethodPost || (request.URL.Path != "/test/seed-usage" && request.URL.Path != "/test/seed-usage-keys") {
				production.ServeHTTP(writer, request)
				return
			}
			if request.Header.Get("X-Test-Seed-Token") != seedToken {
				http.NotFound(writer, request)
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			if request.URL.Path == "/test/seed-usage-keys" {
				fixture, err := seedUsageKeysFixture(store)
				if err != nil {
					http.Error(writer, err.Error(), http.StatusInternalServerError)
					return
				}
				_ = json.NewEncoder(writer).Encode(fixture)
				return
			}
			tenant, err := seedUsageFixture(store)
			if err != nil {
				http.Error(writer, err.Error(), http.StatusInternalServerError)
				return
			}
			fmt.Fprintf(writer, `{"tenant":%q}`, tenant)
		})
	}
	// The worker owns a dedicated cancelable context: ui.stop cancels it
	// before waiting, so the poll loop and any in-flight provider call release
	// deterministically and the SQLite store closes uncontended. A
	// context.Background start here is exactly the shutdown defect this
	// harness must not reintroduce — serve itself cancels the root context.
	workerContext, cancelWorker := context.WithCancel(context.Background())
	server.StartVideoWorker(workerContext)
	server.StartSpeechAsyncWorker(workerContext)
	server.StartSpeechCloneWorker(workerContext)
	server.StartSpeechDesignWorker(workerContext)
	return handler, func() error {
		cancelWorker()
		server.StopVideoWorker()
		server.StopSpeechAsyncWorker()
		server.StopSpeechCloneWorker()
		server.StopSpeechDesignWorker()
		return store.Close()
	}, nil
}

func startConsoleUI(location relay.Location, testAuthority string) (*consoleUI, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listener unavailable: %w", err)
	}
	authority := listener.Addr().String()
	capability := make([]byte, 24)
	if _, err := rand.Read(capability); err != nil {
		listener.Close()
		return nil, fmt.Errorf("seed capability unavailable: %w", err)
	}
	seedToken := hex.EncodeToString(capability)
	handler, closeStore, err := openConsoleHandlerWithSeed(location, authority, testAuthority, seedToken)
	if err != nil {
		listener.Close()
		return nil, err
	}
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 * 1024,
		Handler:           handler,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(listener)
	}()
	return &consoleUI{
		origin:    "http://" + authority,
		seedToken: seedToken,
		stop: func() error {
			_ = server.Close()
			<-done
			return closeStore()
		},
	}, nil
}

func verifyConsolePersistence(origin, password string) error {
	client := &http.Client{Timeout: 10 * time.Second}
	login, err := http.NewRequest("POST", origin+"/admin/api/login", strings.NewReader(fmt.Sprintf(`{"account":"admin","password":%q}`, password)))
	if err != nil {
		return err
	}
	login.Header.Set("Content-Type", "application/json")
	login.Header.Set("Origin", origin)
	response, err := client.Do(login)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("restart login status %d", response.StatusCode)
	}
	var session struct {
		CSRF string `json:"csrf"`
	}
	if json.NewDecoder(response.Body).Decode(&session) != nil {
		return fmt.Errorf("restart login response invalid")
	}
	var cookie string
	for _, value := range response.Cookies() {
		if value.Name == "mr_session" {
			cookie = value.Value
		}
	}
	request, err := http.NewRequest("GET", origin+"/admin/api/workspace/requests", nil)
	if err != nil {
		return err
	}
	request.AddCookie(&http.Cookie{Name: "mr_session", Value: cookie})
	request.Header.Set("X-CSRF-Token", session.CSRF)
	response, err = client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var records struct {
		Total int `json:"total"`
	}
	if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&records) != nil || records.Total < 1 {
		return fmt.Errorf("restart did not retain request history: status=%d total=%d", response.StatusCode, records.Total)
	}
	return nil
}

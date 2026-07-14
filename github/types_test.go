package github

import "testing"

// gh rejects alt text on videos ("cannot set alt text on video"), so a video
// attachment is passed as a bare path while images keep '<file>#<alt>'.
func TestAttachmentFlagValueDropsAltOnVideo(t *testing.T) {
	t.Parallel()
	cases := []struct {
		att  Attachment
		want string
	}{
		{Attachment{Path: "/p/demo.mp4", Alt: "Demo: settings"}, "/p/demo.mp4"},
		{Attachment{Path: "/p/demo.MOV", Alt: "Demo"}, "/p/demo.MOV"},
		{Attachment{Path: "/p/demo.webm", Alt: "Demo"}, "/p/demo.webm"},
		{Attachment{Path: "/p/shot.png", Alt: "settings  tracking"}, "/p/shot.png#settings tracking"},
		{Attachment{Path: "/p/shot.png"}, "/p/shot.png"},
	}
	for _, tc := range cases {
		got, err := tc.att.flagValue()
		if err != nil {
			t.Fatalf("flagValue(%+v): %v", tc.att, err)
		}
		if got != tc.want {
			t.Errorf("flagValue(%+v) = %q, want %q", tc.att, got, tc.want)
		}
	}
}

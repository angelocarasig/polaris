package delivery

import (
	"reflect"
	"testing"
)

func TestUploadedLinks(t *testing.T) {
	body := "## Demo\n\nhttps://github.com/user-attachments/assets/aaa-111\n\n" +
		"![Error state](https://github.com/user-attachments/assets/bbb-222)\n\n" +
		"![again](https://github.com/user-attachments/assets/bbb-222)\n" +
		"See https://github.com/o/r/pull/7 and ![x](https://private-user-images.githubusercontent.com/1/ccc.png?jwt=t)."

	got := UploadedLinks(body, []string{"Login demo", "Error state", " Old\nshot "})
	want := []ProofLink{
		{Title: "Login demo", URL: "https://github.com/user-attachments/assets/aaa-111"},
		{Title: "Error state", URL: "https://github.com/user-attachments/assets/bbb-222"},
		{Title: "Old shot", URL: "https://private-user-images.githubusercontent.com/1/ccc.png?jwt=t"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links = %+v\nwant %+v", got, want)
	}

	got = UploadedLinks(body, []string{"only one"})
	if len(got) != 3 || got[0].Title != "Attachment 1" || got[2].Title != "Attachment 3" {
		t.Fatalf("mismatched counts: links = %+v, want numbered titles", got)
	}

	if got := UploadedLinks("no uploads here", nil); len(got) != 0 {
		t.Fatalf("links = %+v, want none", got)
	}
}

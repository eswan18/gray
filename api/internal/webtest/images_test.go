package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Give the focused field a real browser File, including the text flavor
// some clipboards put beside their picture. Exercise canvas decoding,
// upload, cookie-authenticated display, and saving through the real API.
func TestTaskImages(t *testing.T) {
	h := New(t)
	u := h.SignIn("photographer")
	h.Go("/")
	give := func(field El, kind, name string) {
		t.Helper()
		h.Focus(field)
		var handled bool
		h.measure(field, `function(kind, name) {
			const canvas = document.createElement("canvas");
			canvas.width = 800;
			canvas.height = 240;
			const c = canvas.getContext("2d");
			c.fillStyle = "#203047";
			c.fillRect(0, 0, 800, 240);
			c.font = "32px sans-serif";
			c.fillStyle = "white";
			c.fillText(name, 48, 128);
			const data = Uint8Array.from(atob(canvas.toDataURL().split(",")[1]), s => s.charCodeAt(0));
			const files = new DataTransfer();
			files.items.add(new File([data], name, {type: "image/png"}));
			files.setData("text/plain", "clipboard fallback");
			const options = {bubbles: true, cancelable: true};
			const event = kind === "paste"
				? new ClipboardEvent(kind, {...options, clipboardData: files})
				: new DragEvent(kind, {...options, dataTransfer: files});
			return !this.dispatchEvent(event);
		}`, &handled, kind, name)
		require.True(t, handled)
		h.WaitVisible(Button("Remove " + name))
	}
	loaded := func(name string) {
		t.Helper()
		link := Link("Open " + name + " in a new tab")
		h.WaitVisible(link)
		assert.True(t, strings.HasPrefix(h.Attr(link, "href"), "/api/internal/images/"))
		h.waitUntil("the uploaded picture to load", func(context.Context) (bool, error) {
			var ok bool
			h.measure(link, `function() { return this.querySelector("img").naturalWidth === 800 }`, &ok)
			return ok, nil
		})
	}
	h.WaitVisible(Field("Add a task"))
	h.Type(Field("Add a task"), "Test pictures")
	details := Field("Details")
	h.WaitVisible(details)
	h.Type(details, "Follow up")
	give(details, "paste", "screen.png")
	assert.Equal(t, "Follow up", h.Value(details))
	h.Press("Enter")
	h.WaitText("Added “Test pictures”")
	id := h.taskID(u, "Test pictures")
	h.Go("/task/" + id.String())
	h.WaitVisible(Panel("Test pictures"))
	loaded("screen.png")
	h.Click(Button("Edit description"))
	h.WaitFocus(Field("Description"))
	h.Click(Button("Remove screen.png"))
	give(Field("Description"), "drop", "design.png")
	h.Click(Button("Save"))
	h.WaitGone(Field("Description"))
	h.waitUntil("the description edit to land", func(context.Context) (bool, error) {
		d := h.Task(u, id).Description
		return d != nil && strings.Contains(*d, "design.png") && !strings.Contains(*d, "screen.png"), nil
	})
	give(Field("Add a comment"), "paste", "receipt.png")
	h.Press("Enter")
	h.WaitGone(Button("Remove receipt.png"))
	h.Reload()
	loaded("design.png")
	loaded("receipt.png")
	assert.NotContains(t, h.Text(Panel("Test pictures")), "/api/internal/images/")
	assert.NotContains(t, h.Text(Panel("Test pictures")), "clipboard fallback")
	h.WaitSettled()
	h.Axe("uploaded images")

	h.Phone()
	h.Reload()
	loaded("design.png")
	loaded("receipt.png")
	h.WaitVisible(Button("Attach image to comment"))
	h.Axe("uploaded images on a phone")
	// A drop on the displayed description opens it for editing.
	give(Link("Open design.png in a new tab"), "drop", "extra.png")
	h.WaitVisible(Button("Remove design.png"))
	h.WaitVisible(Field("Description"))
	h.Axe("image previews on a phone")
	h.Click(Button("Cancel"))
	h.WaitGone(Button("Remove extra.png"))
	loaded("design.png")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Give an editor or drop zone a real browser File, including the text flavor
// some clipboards put beside their picture. Exercise canvas decoding,
// upload, cookie-authenticated display, and saving through the real API.
func TestTaskImages(t *testing.T) {
	h := New(t)
	u := h.SignIn("photographer")
	h.Go("/")
	drag := func(field El) {
		t.Helper()
		h.measure(field, `function() {
			const dataTransfer = new DataTransfer();
			dataTransfer.items.add(new File([""], "image.png", {type: "image/png"}));
			this.dispatchEvent(new DragEvent("dragover", {bubbles: true, cancelable: true, dataTransfer}));
		}`, nil)
	}
	give := func(field El, kind, name string) {
		t.Helper()
		if kind == "paste" {
			h.Focus(field)
		}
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
		view := Button("View " + name)
		h.WaitVisible(view)
		h.waitUntil("the uploaded picture to load", func(context.Context) (bool, error) {
			var ok bool
			h.measure(view, `function() {
				const image = this.querySelector("img");
				return image.naturalWidth === 800 && image.getAttribute("src").startsWith("/api/internal/images/");
			}`, &ok)
			return ok, nil
		})
	}
	h.WaitVisible(Field("Add a task"))
	drag(Field("Add a task"))
	h.WaitText("Drop into a new task")
	give(Field("Add a task"), "drop", "draft.png")
	assert.Empty(t, h.Value(Field("Add a task")))
	h.WaitVisible(Field("Details"))
	h.Click(Button("Remove draft.png"))
	h.Type(Field("Add a task"), "Test pictures")
	details := Field("Details")
	h.WaitVisible(details)
	h.Type(details, "Follow up")
	give(details, "paste", "screen.png")
	h.Click(Button("View screen.png"))
	h.WaitVisible(Dialog("screen.png"))
	h.Click(Button("Close image"))
	h.WaitGone(Dialog("screen.png"))
	assert.Equal(t, "Follow up", h.Value(details))
	h.Focus(details)
	h.Press("Enter")
	h.WaitText("Added “Test pictures”")
	id := h.taskID(u, "Test pictures")
	h.Go("/task/" + id.String())
	h.WaitVisible(Panel("Test pictures"))
	loaded("screen.png")
	h.Click(Button("View screen.png"))
	h.WaitVisible(Dialog("screen.png"))
	h.WaitFocus(Button("Close image"))
	h.do("click outside the picture", chromedp.MouseClickXY(16, 16))
	h.WaitGone(Dialog("screen.png"))
	h.WaitFocus(Button("View screen.png"))
	h.Click(Button("Edit description"))
	h.WaitFocus(Field("Description"))
	h.Click(Button("Remove screen.png"))
	// Both destinations are visible before the drag reaches the task.
	drag(Field("Add a task"))
	h.WaitText("Drop into description")
	h.WaitText("Drop into comment")
	drag(Role("group", "Schedule"))
	give(Role("group", "Schedule"), "drop", "design.png")
	h.WaitNoText("Drop into description")
	h.Click(Button("View design.png"))
	h.WaitVisible(Dialog("design.png"))
	h.Press("Escape")
	h.WaitGone(Dialog("design.png"))
	h.WaitVisible(Field("Description"))
	h.Click(Button("Save"))
	h.WaitGone(Field("Description"))
	h.waitUntil("the description edit to land", func(context.Context) (bool, error) {
		d := h.Task(u, id).Description
		return d != nil && strings.Contains(*d, "design.png") && !strings.Contains(*d, "screen.png"), nil
	})
	drag(Role("group", "Organize"))
	h.WaitText("Drop into comment")
	give(Role("group", "Organize"), "drop", "receipt.png")
	h.WaitFocus(Field("Add a comment"))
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
	h.Click(Button("View receipt.png"))
	h.WaitVisible(Dialog("receipt.png"))
	h.WaitVisible(Button("View at actual size"))
	h.Axe("image viewer")
	h.Click(Button("View at actual size"))
	// At actual size the middle of the image can lie outside the viewport.
	fit := Button("Fit image to screen")
	h.WaitVisible(fit)
	b := h.Box(fit)
	assert.Equal(t, float64(800), b.Width)
	h.press(fit, [2]float64{b.X + 30, b.Y + 30})
	h.WaitVisible(Button("View at actual size"))
	h.Click(Button("Close image"))
	h.WaitGone(Dialog("receipt.png"))
	// A drop on the displayed description opens it for editing.
	give(Button("View design.png"), "drop", "extra.png")
	h.WaitVisible(Button("Remove design.png"))
	h.Click(Button("View extra.png"))
	h.WaitVisible(Dialog("extra.png"))
	h.Press("Escape")
	h.WaitGone(Dialog("extra.png"))
	h.WaitVisible(Field("Description"))
	h.Axe("image previews on a phone")
	h.Click(Button("Cancel"))
	h.WaitGone(Button("Remove extra.png"))
	loaded("design.png")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

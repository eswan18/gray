import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { TaskPanelSlot } from "@/slots/task-panel";
import { renderWithProviders } from "@/test/render";

// The placeholder until Task 11's panel replaces it, with this test.
const ID = "0123abcd-0000-4000-8000-000000000000";

it.each(["desktop", "phone"] as const)(
  "is given the task's whole id, and its Close closes it (%s)",
  async (layout) => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    renderWithProviders(<TaskPanelSlot taskId={ID} layout={layout} onClose={onClose} />, {
      layout,
    });
    expect(screen.getByRole("complementary", { name: "Task" })).toHaveAttribute("data-task-id", ID);
    const close = screen.getByRole("button", { name: "Close" });
    expect(close).toHaveClass(layout === "phone" ? "size-11" : "size-7");
    await user.click(close);
    expect(onClose).toHaveBeenCalledTimes(1);
  },
);

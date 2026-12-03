import { render, screen } from "@testing-library/react";

import { App } from "@/app";

it("renders the app's name", () => {
  render(<App />);
  expect(screen.getByRole("heading", { level: 1, name: "Gray" })).toBeInTheDocument();
});

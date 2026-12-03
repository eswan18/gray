import { useQueryClient } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { useLocation } from "react-router";

import { useRefetchGate } from "@/api/refetch-gate";
import { renderWithProviders } from "@/test/render";
import { useTheme } from "@/theme/theme";

function Probe() {
  const { theme } = useTheme();
  const location = useLocation();
  const client = useQueryClient();
  const gate = useRefetchGate();
  const phone = window.matchMedia("(max-width: 767px)").matches;
  return (
    <p>
      {location.pathname} {theme} {phone ? "phone" : "desktop"}{" "}
      {client.getDefaultOptions().queries?.retry === false ? "no-retry" : "retry"}{" "}
      {gate.held ? "held" : "free"}
    </p>
  );
}

it("gives a component a router, the theme, a query client, the refetch gate and the layout", () => {
  renderWithProviders(<Probe />, { url: "/task/0123abcd", layout: "phone" });
  expect(screen.getByText("/task/0123abcd light phone no-retry free")).toBeInTheDocument();
  expect(document.documentElement).toHaveAttribute("data-theme", "light");
});

it("is a desktop at / by default", () => {
  renderWithProviders(<Probe />);
  expect(screen.getByText("/ light desktop no-retry free")).toBeInTheDocument();
});

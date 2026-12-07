import { sheet } from "@/ui/surface";

/**
 * Asserts that el is a phone's sheet as SheetContent draws it
 * (features/phone/sheet.tsx): on the sheet surface, and marked for the
 * toasts, which lie under its header (ui/toast.tsx).
 */
export function expectPhoneSheet(el: HTMLElement) {
  expect(el).toHaveAttribute("data-phone-sheet");
  expect(el).toHaveClass(...sheet.split(" "));
}

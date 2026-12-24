import * as React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { closedPopup } from "../../lib/dismiss";
export const Dialog = DialogPrimitive.Root;
export const DialogTitle = DialogPrimitive.Title;
export function DialogContent({
  children,
  container,
  onPointerDownOutside,
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Content> & {
  // Where it is drawn: the full-screen element while there is one.
  container?: Element | null;
}) {
  return (
    <DialogPrimitive.Portal container={container ?? undefined}>
      <DialogPrimitive.Overlay className="modal-backdrop" />
      <DialogPrimitive.Content
        className="modal modal-content"
        aria-describedby={undefined}
        {...props}
        onPointerDownOutside={(e) => {
          // It closed a popup in the dialog; the next one closes the dialog.
          if (closedPopup(e.detail.originalEvent)) e.preventDefault();
          onPointerDownOutside?.(e);
        }}
      >
        {children}
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  );
}

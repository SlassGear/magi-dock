import * as React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
export const Dialog = DialogPrimitive.Root;
export const DialogTitle = DialogPrimitive.Title;
export function DialogContent({
  children,
  container,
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
      >
        {children}
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  );
}

"use client"

import * as React from "react"
import * as CollapsiblePrimitive from "@radix-ui/react-collapsible"

const Collapsible = CollapsiblePrimitive.Root
const CollapsibleTrigger = CollapsiblePrimitive.Trigger

// className goes on an inner element: padding on the animated element itself
// would keep it from reaching height 0. Space the content from the trigger with
// padding, not margin, which isn't part of the measured height.
function CollapsibleContent({
  className,
  children,
  ...props
}: Omit<React.ComponentProps<typeof CollapsiblePrimitive.Content>, "asChild">) {
  return (
    <CollapsiblePrimitive.Content
      className="data-[state=open]:animate-collapsible-open data-[state=closed]:animate-collapsible-close motion-reduce:animate-none!"
      {...props}
    >
      <div className={className}>{children}</div>
    </CollapsiblePrimitive.Content>
  )
}

export { Collapsible, CollapsibleTrigger, CollapsibleContent }

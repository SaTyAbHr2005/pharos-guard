"use client";

import { Button } from "@/ui/astryx";
import { Message } from "@/ui/message";

export default function Failed({ retry }: { retry: () => void }) {
  return (
    <Message
      title="This page could not be shown."
      next={<Button label="Try again" variant="primary" onClick={retry} />}
    >
      <p>Something in the dashboard went wrong. Nothing was changed.</p>
    </Message>
  );
}

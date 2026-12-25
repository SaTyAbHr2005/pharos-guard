import type { ReactNode } from "react";
import { Button } from "./astryx";
import css from "./message.module.css";
import { Mark } from "./signs";

export function Message({
  title,
  children,
  next,
  inside = false,
}: {
  title: string;
  children?: ReactNode;
  next?: ReactNode;
  /** The page has a title of its own */
  inside?: boolean;
}) {
  const Title = inside ? "h2" : "h1";
  return (
    <section className={css.message}>
      <Mark size={36} />
      <Title>{title}</Title>
      {children}
      {next && <div className={css.next}>{next}</div>}
    </section>
  );
}

export const Command = ({ children }: { children: string }) => (
  <code className={css.code}>{children}</code>
);

/** What a page shows when the API gave no good answer. */
export function Problem({ status, again, of }: { status: number; again: string; of?: string }) {
  if (status === 404 || status === 403) return <NoAccess of={of} />;
  if (status === 422) {
    return (
      <Message
        title="This address is not right."
        next={<Button label="Show all sessions" href="/sessions" />}
      >
        <p>A part of it is missing or was changed.</p>
      </Message>
    );
  }
  return (
    <Message
      title="The server does not answer."
      next={<Button label="Try again" href={again} variant="primary" />}
    >
      <p>So nothing can be shown right now. It is often over after a minute.</p>
      <p>Your agents are still protected. Each computer keeps its policies.</p>
    </Message>
  );
}

/** The same words for "not there" and "not yours", because the difference says something. */
export const NoAccess = ({ of = "session" }: { of?: string | undefined }) => (
  <Message
    title="There is nothing here for you."
    next={<Button label="Show your sessions" href="/sessions" />}
  >
    <p>This {of} does not exist, or it belongs to somebody else.</p>
  </Message>
);

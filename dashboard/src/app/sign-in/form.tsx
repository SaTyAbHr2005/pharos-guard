"use client";

import { type FormEvent, useEffect, useState } from "react";
import { ZONE_COOKIE } from "@/time";
import { Button, TextInput } from "@/ui/astryx";
import css from "./page.module.css";

const ID = /^ten_[0-7][0-9A-HJKMNP-TV-Z]{25}$/;

export function SignInForm(given: {
  company: string;
  next: string;
  problem: string | undefined;
  note: string | undefined;
}) {
  const [company, setCompany] = useState(given.company);
  const [problem, setProblem] = useState(given.problem);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    // The pages are made on the server, which does not know the time zone.
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    // biome-ignore lint/suspicious/noDocumentCookie: not every browser has another way
    document.cookie = `${ZONE_COOKIE}=${zone}; path=/; max-age=31536000; samesite=lax`;
    // Coming back with the browser's own button shows the page as it was left.
    const wake = () => setBusy(false);
    window.addEventListener("pageshow", wake);
    return () => window.removeEventListener("pageshow", wake);
  }, []);

  function go(event: FormEvent) {
    event.preventDefault();
    const id = company.trim();
    if (!ID.test(id)) {
      setProblem(
        "The ID starts with ten_ and has 30 letters and digits. It is in the message of the person who manages Pharos.",
      );
      return;
    }
    setBusy(true);
    window.location.assign(
      `/sign-in/start?${new URLSearchParams({ company: id, next: given.next })}`,
    );
  }

  return (
    <form className={css.form} onSubmit={go} noValidate>
      {given.note && !problem && <p className="small">{given.note}</p>}
      <TextInput
        label="ID of your company"
        value={company}
        onChange={(value) => {
          setCompany(value);
          setProblem(undefined);
        }}
        htmlName="company"
        size="lg"
        placeholder="ten_"
        autoComplete="organization"
        autoCapitalize="none"
        hasAutoCorrect={false}
        hasSpellCheck={false}
        status={problem ? { type: "error", message: problem } : undefined}
      />
      <Button
        type="submit"
        variant="primary"
        size="lg"
        label="Go to the login of my company"
        isLoading={busy}
      />
      <p className="small quiet">Pharos never asks for your password.</p>
    </form>
  );
}

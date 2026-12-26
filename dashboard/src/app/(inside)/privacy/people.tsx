"use client";

import Link from "next/link";
import { useActionState, useEffect, useRef, useState } from "react";
import type { FoundPerson } from "@/server/api";
import { plain } from "@/text";
import { day } from "@/time";
import { Button, TextArea, TextInput } from "@/ui/astryx";
import { CopyForm } from "@/ui/copy";
import { Hostile } from "@/ui/hostile";
import list from "../reports/page.module.css";
import switches from "../stops/stops.module.css";
import { type People, workOnPerson } from "./actions";
import css from "./page.module.css";

/** Find a person, and then save a copy of the data or ask that it is deleted. */
export function FindPerson({
  reader,
  zoneName,
  problem,
}: {
  /** The ID of who reads this page */
  reader: string;
  zoneName: string;
  /** Why the last copy could not be made */
  problem: string | null;
}) {
  const [state, act, busy] = useActionState(workOnPerson, null);
  const [name, setName] = useState(state?.typed ?? "");
  const told = useRef<HTMLParagraphElement>(null);
  const search = state && !state.about ? state : null;
  useEffect(() => {
    if (state) told.current?.focus();
  }, [state]);
  const found = state?.found ?? null;
  const words = busy
    ? "Sending it."
    : (state?.problem ??
      state?.done ??
      (search && found
        ? found.length === 0
          ? "Nobody was found."
          : found.length === 1
            ? "One person was found."
            : `${found.length} people were found.`
        : problem));
  const wrong = !busy && (state ? Boolean(state.problem) : Boolean(problem));

  return (
    <div className={css.find} aria-busy={busy}>
      <form action={act} className={css.search} data-no-print>
        <TextInput
          label="Name or email"
          description="At least 2 letters. The search is written down in the access log."
          value={name}
          onChange={setName}
          htmlName="name"
          autoComplete="off"
          hasSpellCheck={false}
          status={search?.problem ? { type: "error", message: search.problem } : undefined}
        />
        <Button type="submit" label="Find" />
      </form>
      <p
        ref={told}
        role="status"
        tabIndex={-1}
        className={css.told}
        data-problem={wrong || undefined}
      >
        {words}
      </p>
      {found && found.length > 0 && (
        <ul>
          {found.map((person) => (
            <li key={person.id} className={list.report}>
              <h3>
                <Hostile>{person.name}</Hostile>
              </h3>
              <p className="small quiet">
                <Hostile>{person.email ?? "No email is known"}</Hostile>
                {person.last_seen_at && `, last seen on ${day(person.last_seen_at, zoneName)}`}
              </p>
              {person.id === reader ? (
                <p>
                  This is you.{" "}
                  <Link href="/activity" prefetch={false}>
                    Use My activity
                  </Link>
                </p>
              ) : (
                <One
                  person={person}
                  act={act}
                  busy={busy}
                  last={state?.about === person.id ? state : null}
                />
              )}
            </li>
          ))}
        </ul>
      )}
      {found?.length === 20 && (
        <p className="small quiet">Only 20 people are shown. Write more of the name.</p>
      )}
    </div>
  );
}

function One(given: {
  person: FoundPerson;
  act: (form: FormData) => void;
  busy: boolean;
  /** What came back for this person */
  last: People | null;
}) {
  const { person, act, busy, last } = given;
  const [note, setNote] = useState(last?.note ?? "");
  const box = useRef<HTMLDetailsElement>(null);
  const name = plain(person.name);
  useEffect(() => {
    if (!last?.done) return;
    setNote("");
    if (box.current) box.current.open = false;
  }, [last]);
  return (
    <>
      <p className="small">
        <Link href={`/privacy/log?about=${person.id}`} prefetch={false}>
          Who looked at it<span className="unseen">: {name}</span>
        </Link>
      </p>
      <div className={switches.switch}>
        <details data-no-print>
          <summary>
            Save a copy of the data<span className="unseen">: {name}</span>
          </summary>
          <p className={css.explains}>
            The file holds what Pharos keeps about this person, also who looked and which incidents
            there are. Notes and evidence of incidents are not in it. If your browser says that the
            download failed, the file is not complete.
          </p>
          <CopyForm label="Save a copy of the data" about={name} person={person.id} />
        </details>
        <details ref={box} open={Boolean(last?.problem)} data-no-print>
          <summary>
            Ask to delete the data<span className="unseen">: {name}</span>
          </summary>
          <form
            action={act}
            onSubmit={(event) => {
              if (busy) event.preventDefault();
            }}
          >
            <p>
              This is for somebody who cannot sign in any more. Somebody else has to decide, so
              nothing is deleted now.
            </p>
            <input type="hidden" name="person" value={person.id} />
            <TextArea
              label="Note"
              description="10 to 500 letters. Whoever decides reads it, and the person can read it too."
              value={note}
              onChange={setNote}
              htmlName="note"
              rows={3}
              maxLength={500}
              htmlMaxLength={500}
              status={last?.problem ? { type: "error", message: last.problem } : undefined}
            />
            <div>
              <Button type="submit" label="Make the request" />
            </div>
          </form>
        </details>
      </div>
    </>
  );
}

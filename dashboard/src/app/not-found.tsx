import { Button } from "@/ui/astryx";
import { Scene } from "@/ui/scene";
import css from "./not-found.module.css";

export const metadata = { title: "No light here" };

export default function NotFound() {
  return (
    <Scene light={false}>
      <main className={css.words}>
        <h1>No light here.</h1>
        <p>There is no page at this address.</p>
        <Button label="Go to the overview" href="/" variant="primary" />
      </main>
    </Scene>
  );
}

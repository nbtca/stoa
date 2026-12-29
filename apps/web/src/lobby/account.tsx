import { signIn, signOut } from "../api.ts";
import { me, signInMethod } from "../stores/room.ts";
import { Button } from "../ui/button.tsx";
import styles from "./lobby.module.css";

export function SignedIn() {
  const person = me.value;
  if (person === undefined) {
    return null;
  }
  return person ? (
    <p className={styles.account}>
      <span>已登录为 {person.name}</span>
      <Button onClick={() => void signOut()} variant="link">
        退出登录
      </Button>
    </p>
  ) : (
    <p className={styles.account}>
      <Button onClick={() => signIn(location.pathname)} variant="link">
        用 {signInMethod.value}
      </Button>
    </p>
  );
}

---
diataxis: tutorial
devices: [web, mac]
description: Sign up for the hosted service with GitHub, get a control plane of your own, connect the Mac app to it, and delete the account.
---

# Sign up for the hosted service

In this tutorial you sign up for the hosted service with your GitHub account. You get a
control plane of your own, and the account page shows its address. Then you sign in from
Dragon Rider on your Mac with the same account. At the end you learn how to delete the
account. It takes about five minutes.

The hosted service is the shortest way in. You need only a browser and the Mac app: you
type no command and you hold no key. See [Direction](../explanation/direction.md) for why
it exists.

**What you'll have at the end:** an account on the hosted service, a control plane at an
address of its own, and the Mac app connected to it.

## Before you start

- A GitHub account. One GitHub account gets one account on the service. The page also has
  **Sign Up with Apple** and **Sign Up with Google**, which work the same way; this
  tutorial uses GitHub.
- The address of the hosted service, such as `agentloops.dev`. Whoever runs the service
  gives it to you. To run one yourself, see
  [Run the hosted service](../how-to/run-the-hosted-service.md).
- Dragon Rider on your Mac, for step 3.

## 1. Sign up with GitHub

1. Open the address of the hosted service in your browser.

   The page says **Dragon Rider**, and under it: "Sign up and you get a control plane of your
   own. You type no command and hold no key."
2. Click **Sign Up with GitHub**.

   If the page says **Sign-up is not open yet.**, the service is not ready to take
   accounts. Ask whoever runs it.
3. GitHub asks you to sign in and to let the app see who you are. Approve it.

   The service reads only your GitHub id and login, once. Then it forgets the GitHub token.
   See [Privacy](../privacy.md#the-hosted-service) for what it keeps.

## 2. See your account page

The first time you sign in, the service makes your account and starts your control plane.
Then it sends this browser to **Your account**. A sign-in lasts 30 days in this browser.

Read what the page shows:

- **Signed in with GitHub as** your GitHub login.
- **Your control plane is at** its address, such as `k3v9x0qa7b.cp.agentloops.dev`. The
  first part, ten letters and digits, is your account's name. It is random, so it says
  nothing about who you are.
- **Sign Out**.
- **Delete Account**, at the bottom.

The control plane has no web page of its own. You use it from the Mac app, and from a phone
that pairs from the Mac.

Your control plane stops when nothing has used it for 15 minutes, and starts again at the
next request. This keeps the service small. A machine or a client that stays connected
keeps it running. So the first request after a quiet time can take a moment longer.

## 3. Connect the Mac app

1. Open Dragon Rider on your Mac.
2. Choose **Settings ▸ Control plane ▸ Connect to Another…**.
3. Click **Sign In to agentloops.dev**, and sign in with the same GitHub account.

   The service sends a code back to the app. You type nothing. The app pairs with your control plane, and this Mac joins it
   as a machine.

To use your agents from a phone, pair the phone from the Mac. See
[Connect a window or phone](../how-to/connect-a-window-or-phone.md).

## 4. Delete the account

Do this step only when you want to stop using the service. You cannot undo it.

**Delete Account** stops your control plane and deletes everything it keeps: your people,
clients, machines and settings, and its control key. Your machines and their agents are
not deleted; they stay where they are. The service asks for the account's name first, so
that one wrong click deletes nothing.

1. On **Your account**, find the account's name in the **Delete Account** section. It is
   the ten letters and digits at the start of your control plane's address.
2. Type the name in the box beside **Delete Account**.
3. Click **Delete Account**.

   The page says **Your account and its control plane are deleted.** You are signed out.
   Every paired client loses its control plane: the address no longer answers.

If you type a different name, the page tells you to type the account's name, and shows the
name. It deletes nothing. If the page says **Not everything could be deleted. Delete the
account again.**, click **Delete Account** again.

The same GitHub account can sign up again later. It gets a new, empty control plane at a
new address.

## What you learned

- **Sign Up with GitHub** makes the account and its control plane.
- The same button signs you in again, and **Your account** shows where your control plane
  is.
- The Mac app signs in with the same account and connects with nothing to type.
- **Delete Account** deletes the control plane and all it keeps, but not your machines.

## Where next

- [Connect a window or phone](../how-to/connect-a-window-or-phone.md): pair another
  client.
- [The control plane](../explanation/control-plane.md): what your control plane does, and
  why every client is trusted alike.
- [Run the hosted service](../how-to/run-the-hosted-service.md): for whoever runs the
  service.
- [Terms](../terms.md) and [Privacy](../privacy.md).

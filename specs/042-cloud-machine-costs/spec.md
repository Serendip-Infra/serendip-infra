# Spec 042: What cloud machines cost

Status: Approved by the user, 2026-12-30, with the answers at the end.

Order: beside spec 041. It adds to spec 030, which left "cloud billing
imports" out.

Azure analogue: **Cost Management**: cost analysis from the meters' prices, and the invoice it's checked against.

## Problem

1. **Costs are made for machines you bought.** An expense is a purchase spread over years, an amount a month, or a bill. A rented machine
   costs by the hour, only while it's on, and its disk costs all the time. Staging can't be entered correctly today: an amount a month
   would charge for the nights it's off.
2. **Somebody has to look up every price.** Serendip knows how big each machine is, but not where it runs or what that costs.
3. **Nothing says whether the figures are right.** A cloud shows what it really charged. There's nowhere to compare it.

## What the cross-check showed (staging's Google project, 2026-12-30)

Google's daily costs beside hours × list price, for the days Google had finished billing:

| Days | Google | Machines and disks | With the gateway and its downloads |
|---|---|---|---|
| Five days, machines with their own public address | $0.59 | $0.62 | the same |
| Three days, machines behind a network gateway, as staging is | $5.21 | $3.71 | $5.44 |
| All | $5.80 | $4.33 | $6.06 (4% over) |

What it teaches:

- **Hours × list price is right** for machines and disks: within 2 cents a day.
- **Downloads cost.** The gateway takes $0.045 for each GB. The three days downloaded 36 GB, mostly container images, for $1.63. Serendip can't see
  that today, and leaving it out made the sum 25% too low.
- **The cloud's page is late.** On 2026-12-30 it showed $0.74 for a day that comes to about $3. A comparison must use finished days only.
- **Only what really ran counts.** A machine that Google refused to create was first counted for 11 days.
- **Types differ.** One of staging's machines costs 40% more than the others of its size.

## Scope

### In

1. **A price by the hour for a machine,** which counts only while the machine is on, and a price by the month for its disk, which counts always.
   One price can cover several machines of the same type.
2. **When a machine was on** comes from what Serendip already records every 5 minutes. Hours when Serendip itself was off are shown as not
   known, never as free and never guessed.
3. **Charges that belong to the cluster,** such as a network gateway or an address, by the hour or month, as shared cost.
   Downloads too: a price for each GB, times what the machines received, which Serendip measures. It says that this is an upper limit: some of
   it is traffic between machines or isn't charged.
4. **Google's prices, fetched on request.** Serendip recognises a Google machine, its type and its region, and fills in the price from Google's
   public price list. The person sees the prices and saves them. Other clouds, and anything not recognised, are typed in.
5. **Checking against the real bill.** Enter what the cloud says it charged for a period: Serendip shows its own figure beside it and the
   difference, by machine, disk and shared. The last two days are left out, because clouds bill late.
6. **Tuning.** If the person agrees, that period uses the real amount, spread the way Serendip worked it out. Prices aren't changed
   silently, and every figure says whether it's worked out or from the bill (constitution 6).
7. **Credits.** A free trial's credit: the amount and its end date, how much is left by Serendip's figure, and when it runs out at the present
   pace. An alert before that, through the budgets that exist.
8. **What a size costs:** the cost an hour now, and what a stopped machine still costs, on the Costs page.
9. **Another currency for reading.** Costs are kept in one currency. The Costs page can also show them in another, such as LKR or EUR, at a rate the
   person types with its date, and says so beside the figures. Budgets and bills stay in the one they were entered in.
10. The console, the CLI, the API and assistants alike (constitution 7). Only an Owner at `/` sees or changes any of it, as today.

### Out

- **Reading the bill from Google by itself.** That needs its billing export to BigQuery and a key kept in Serendip. A later step, if entering one
  number a month proves too much.
- AWS and Azure price lists. Their machines can be entered by hand.
- Discounts for long use, network traffic by app, uploads to the internet, exchange rates fetched by Serendip, invoices.
- Turning machines on or off to save money.

## Affected resources and capabilities

- **Expense:** hourly prices, and which machines they cover. **InsightsSettings:** the credit.
- **Node:** its cloud, type and region, as reported by the cluster.
- **Cost collector and analysis:** hours on, the bill comparison.
- **A price source** as a provider, so `core/` knows nothing about Google (constitution 1).
- **Costs page, budgets, alerts, CLI and MCP.** Docs: the cost guide, `docs/build-vs-adopt.md`.

## Acceptance criteria

1. With staging's prices entered, a day when the workers ran 3 hours charges them 3 hours, within one 5-minute sample at each end, and their disks for 24.
2. Hours when Serendip was off are shown as not known, with the most they could have cost.
3. For all seven of staging's machines, the fetched price is the one in Google's list, and nothing is saved before a person says so.
4. With no internet, or for a machine that isn't Google's, prices can be typed in and everything else works.
5. For one full week of staging, Serendip's figure and Google's differ by less than 10%, and the difference is explained line by line.
6. After tuning to a bill, the parts add up to the bill to the cent, and each says it comes from one.
7. The credit's end is forecast from the last 7 days, and an alert comes before it runs out.
8. A one-machine install that enters nothing sees no change, and idle memory doesn't grow measurably (constitution 4).
9. Someone who isn't an Owner at `/` sees none of it.
10. Shown in another currency, every figure is the kept one times the rate, with the rate and its date beside it.
11. The user has compared the Costs page with Google's billing page, and accepts it.

## Answered by the user, 2026-12-30

1. **The order:** beside spec 041.
2. **The bill:** Google's total is typed in once a month, to begin with.
3. **Currency:** US dollars for staging. LKR, EUR and others are a conversion for reading (item 9).

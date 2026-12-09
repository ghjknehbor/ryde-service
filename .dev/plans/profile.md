# T-17 Profile read and update for passenger and driver

Branch `feature/profile` (worktree `ryde-service-profile`), from `main` 8006fa5. Staged only, the user commits.

## Four views

- **Business**: a passenger or driver opens "My profile" in the app and sees their name, email,
  phone, photo and rating. They can change their picture and each field. A driver also sees and
  changes their vehicle, licence number and payout account. The driver photo is what the
  passenger sees after a driver is assigned, so a change shows on the next booking at once.
- **Domain**: a ride-hailing account profile. Email and phone are login identifiers and must stay
  unique per role. The vehicle is what passengers are told to look for, so it cannot change while
  a passenger is waiting for it. The payout account is held by the payment gateway, not by Ryde.
- **Tech design**: below.
- **Instructions**: the steps under Build order, each with its check.

## Decisions (user, 2026-12-09)

| ID  | Decision                                                                                    |
| --- | ------------------------------------------------------------------------------------------- |
| D1  | Photos are stored on the local disk of the service and served by the service itself.        |
| D2  | Email, phone and password change with the access token alone: no current password, no code. |
| D3  | Drivers can change vehicle, licence number and payout account.                              |
| D4  | No account delete. Photo delete is allowed (it is the photo's CRUD).                        |
| D5  | New branch from main, kept apart from the open T-16 work.                                   |

## Assumptions (coordinator; listed in README for the user to accept)

| ID  | Assumption                                                                                                                                                                                                                                                                                                                 |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A1  | A password change revokes every refresh token of the account in the same transaction. Access tokens already issued stay valid until they expire (15 min).                                                                                                                                                                  |
| A2  | Photos: JPEG or PNG, at most 5 MiB and 4000 x 4000 px. The service decodes and re-encodes them as JPEG, which removes EXIF data such as GPS position. Files get a random 128-bit name; the stored `profile_photo_url` is the full public URL, so every existing reader (login, booking, tracking) keeps working unchanged. |
| A3  | Photo links are public, no token: image loaders in the apps send no Authorization header. A link cannot be guessed (128-bit random name).                                                                                                                                                                                  |
| A4  | The vehicle is replaced in place (the `vehicles` row is one per driver). It is refused with 409 `DRIVER_BUSY` while the driver is `offered`, `awaiting_payment` or `on_booking`. Past bookings point to the same row, so their receipts show the new vehicle (gap row).                                                    |
| A5  | The licence number is never sent back in full: the profile shows the last 4 characters.                                                                                                                                                                                                                                    |
| A6  | The payout account is validated as at registration, but not stored: the gateway is not integrated (G-2). The profile reports `payout_account_linked`.                                                                                                                                                                      |
| A7  | `GET /passengers/:id` (G-5) stays as it is; `/passengers/me` is its replacement, so G-5 can now be closed by removing it (product owner).                                                                                                                                                                                  |
| A8  | Gap IDs start at G-46: the open branch feature/driver-availability already uses G-40..G-45.                                                                                                                                                                                                                                |

## Contract

`api_contract/passenger/passenger_profile.yaml`, `api_contract/driver/driver_profile.yaml`.

| Method       | Path                                     | Role      | Result                                              |
| ------------ | ---------------------------------------- | --------- | --------------------------------------------------- |
| GET          | /api/v1/passengers/me                    | passenger | 200 profile                                         |
| PATCH        | /api/v1/passengers/me                    | passenger | 200 profile; 400, 409 EMAIL_TAKEN / PHONE_TAKEN     |
| PUT          | /api/v1/passengers/me/photo              | passenger | 200 profile; 400 PHOTO_INVALID, 413 PHOTO_TOO_LARGE |
| DELETE       | /api/v1/passengers/me/photo              | passenger | 200 profile                                         |
| GET          | /api/v1/drivers/me                       | driver    | 200 profile with vehicle                            |
| PATCH        | /api/v1/drivers/me                       | driver    | as passenger, plus `licence_number`                 |
| PUT          | /api/v1/drivers/me/vehicle               | driver    | 200 profile; 409 PLATE_TAKEN, DRIVER_BUSY           |
| PUT          | /api/v1/drivers/me/payout-account        | driver    | 200 profile (A6)                                    |
| PUT / DELETE | /api/v1/drivers/me/photo                 | driver    | as passenger                                        |
| GET          | /api/v1/media/profile-photos/{file_name} | none      | the JPEG                                            |

## Design

| Layer      | File                                                | Change                                                                                                                                               |
| ---------- | --------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| model      | model/profile.go (new)                              | `AccountChanges`; errors ErrDriverBusy, ErrPhotoInvalid, ErrPhotoTooLarge, ErrPhotoNotFound                                                          |
| media      | media/photo.go (new)                                | `NormalizePhoto`: size, format and pixel checks, re-encode to JPEG                                                                                   |
| media      | media/local_store.go (new)                          | `LocalPhotoStore`: Save (random name), Delete, URL, NameFromURL, Open for serving                                                                    |
| repository | repository/profile.go (new)                         | role-bound `ProfileRepository` (uses `tablesFor`): UpdateAccount (one tx, revokes refresh tokens on password change), SetPhoto (returns the old URL) |
| repository | repository/passenger.go                             | passenger columns add photo and rating                                                                                                               |
| repository | repository/driver.go                                | GetProfile (driver + vehicle), ReplaceVehicle (driver row locked, busy check)                                                                        |
| service    | service/profile.go (new)                            | role-bound `ProfileService`: UpdateAccount (reuses normalizeEmail, NormalizePhone, validatePassword), SetPhoto, RemovePhoto                          |
| service    | service/driver.go                                   | Profile, ReplaceVehicle (reuses validateVehicle), UpdatePayoutAccount (reuses validatePayoutAccount)                                                 |
| controller | controller/profile/photo-endpoints.go (new)         | shared PUT/DELETE photo handlers, like auth.Endpoints                                                                                                |
| controller | controller/passenger/profile-controller.go          | /passengers/me routes added                                                                                                                          |
| controller | controller/driver/profile-controller.go (new)       | /drivers/me routes                                                                                                                                   |
| controller | controller/system/profile-photo-controller.go (new) | public photo download                                                                                                                                |
| middleware | middleware.go                                       | LimitRequestBody takes larger limits per route (photo upload)                                                                                        |
| config     | config.go                                           | PROFILE_PHOTO_DIR, PUBLIC_BASE_URL                                                                                                                   |
| wiring     | server/router.go, cmd/ryde-service/main.go          | new controllers                                                                                                                                      |
| docs       | README.md, .env.example, .gitignore                 | section, gaps G-46+, env vars, photo dir ignored                                                                                                     |

No migration: every column exists in 0001.

## Build order (each step: go build ./..., go vet ./..., go test ./... green)

1. Contracts (two yaml files).
2. model + media (photo processing, local store) with tests in test/media.
3. repository + integration tests (fresh docker compose DB).
4. service + tests with fakes.
5. controllers, middleware, config, router, main + controller and router tests.
6. README, .env.example, .gitignore.
7. Final: go build, go vet, go vet -tags integration, staticcheck, go test -count=1 ./..., gofmt -l, integration on a fresh DB.

## Review

security-engineer: uploads, input, the token-only identifier change (D2), the public photo route.

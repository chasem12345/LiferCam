# Updating LiferCam

This is for the Docker install ([docker.md](docker.md)). Run the commands in
the folder you cloned LiferCam into.

## What is kept

An update changes the program only. Your own files stay where they are:

- `config`: the settings, with the camera's password
- `data`: every visit, picture, clip, sound and answer of yours
- `models`: the model files. A version that wants newer ones downloads them at
  its first start ([docker.md](docker.md), "The model files"). If your
  `compose.yaml` mounts the folder with `:ro`, take that off for this to work.
- `compose.yaml` and `.env`: your copies. Git leaves them alone.

The new version may add to the database when it starts. It does not remove or
rewrite what was there. The tests open databases made by earlier versions and
check that every row is still there.

## Make a copy first

Do this before each update. It is also the only sure way back.

1. Write down the version you have now:

   ```sh
   git log -1 --oneline
   ```

   The foot of the Settings page says which build is running ("LiferCam 0.1,
   build 5657f8c2988c of 26 Dec 2026"). Its id is the start of the id that
   `git log -1` prints for the code it was built from.

2. Stop LiferCam, so nothing changes while you copy:

   ```sh
   docker compose stop
   ```

3. Copy the settings and the data to a folder outside this one. Pictures and
   clips can be large, so look at the size first:

   ```sh
   du -sh data
   mkdir ../lifercam-backup
   cp -a config data ../lifercam-backup/
   ```

   If `.env` points `LIFERCAM_CONFIG_DIR` or `LIFERCAM_DATA_DIR` somewhere
   else, copy those folders instead. If you are told "permission denied", put
   `sudo` in front.

   Copy the whole `data` folder, not only `lifercam.db`. Recent visits can be
   in the file beside it, `lifercam.db-wal`.

   The copy holds the camera's password. Keep it private.

## Update

```sh
git pull
docker compose up -d --build
```

This builds the new version and starts it. Then open the page and check that
your visits and cameras are there.

`compose.yaml` is yours, so `git pull` never changes it. If
`compose.example.yaml` changed, compare the two by hand.

### Things that can look new

- A setting your file does not mention gets its usual value. Listening for
  birds and "Get a text and photos about each bird" are **on** unless you turned
  them off. Video clips and Home Assistant are **off** unless you turned them on.
- If your visits are from before the Check page, named birds wait there until
  you say yes. Nothing is lost.
- A settings file written by hand: saving from the Settings page writes the
  whole file again. Entries LiferCam does not know are left out, and `~/` in a
  folder name is written in full. Your other values stay.

## Going back

An older version may not know about newer things. It could clear pictures that
the newer one kept for you, and saving its Settings page drops newer settings.
So go back to the old program **and** your copy. Visits recorded since the
update are not in the copy. Move them aside rather than deleting them.

```sh
docker compose down
git checkout <the version you wrote down>
mkdir ../lifercam-after-update
mv config data ../lifercam-after-update/
cp -a ../lifercam-backup/config ../lifercam-backup/data .
docker compose up -d --build
```

`docker compose down` removes the container, not your folders. Git will say
you are in a "detached HEAD" state. That only means you are on an older
version.

To move forward again later:

```sh
git checkout main
git pull
docker compose up -d --build
```

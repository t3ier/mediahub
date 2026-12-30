// Commande mediahub : plateforme média unifiée (films et séries).
//
//	mediahub serve        [--config chemin]            démarre le serveur web
//	mediahub backup       [--config chemin]            sauvegarde la base (VACUUM INTO) et vérifie la copie
//	mediahub set-password [--config chemin] --user nom crée ou met à jour un utilisateur (mot de passe lu sur l'entrée standard)
//	mediahub version
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"syscall"
	"time"

	"mediahub/internal/auth"
	"mediahub/internal/backup"
	"mediahub/internal/cfgedit"
	"mediahub/internal/config"
	"mediahub/internal/jobs"
	"mediahub/internal/logbuf"
	"mediahub/internal/notify"
	"mediahub/internal/renumber"
	"mediahub/internal/store"
	"mediahub/internal/telemetry"
	"mediahub/internal/tmdb"
	"mediahub/internal/web"
)

// Version est renseignée à la compilation : -ldflags "-X main.Version=v0.1.0".
var Version = "dev"

// Repo : dépôt GitHub des releases (« propriétaire/nom »), inscrit par la compilation de release ; le fichier de
// configuration (update.repo) l'emporte.
var Repo = ""

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = cmdServe(os.Args[2:])
	case "backup":
		err = cmdBackup(os.Args[2:])
	case "set-password":
		err = cmdSetPassword(os.Args[2:])
	case "refresh-episodes":
		err = cmdRefreshEpisodes(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println(Version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "erreur:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: mediahub serve|backup|set-password|refresh-episodes|version [--config chemin]")
}

func openStore(cfg *config.Config) (*store.Store, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return nil, err
	}
	return store.Open(filepath.Join(cfg.DataDir, "mediahub.db"))
}

func loadFlags(name string, args []string, extra func(*flag.FlagSet)) (*config.Config, *flag.FlagSet, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	cfgPath := fs.String("config", "", "chemin du fichier de configuration YAML")
	if extra != nil {
		extra(fs)
	}
	if err := fs.Parse(args); err != nil {
		return nil, nil, err
	}
	cfg, err := config.Load(*cfgPath)
	return cfg, fs, err
}

func cmdServe(args []string) error {
	cfg, _, err := loadFlags("serve", args, nil)
	if err != nil {
		return err
	}
	if cfg.Update.Repo == "" {
		cfg.Update.Repo = Repo
	}
	logs := logbuf.New(1000)
	logger := slog.New(logs.Handler(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if got, err := backup.ApplyPending(cfg.DataDir, time.Now()); err != nil {
		logger.Error("restauration", "err", err)
	} else if got != "" {
		logger.Warn("base restaurée depuis une sauvegarde", "fichier", got)
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	// Formats personnalisés communs aux séries et aux films : aligne les deux listes (ne fait rien si elles le sont déjà).
	if rep, err := cfgedit.MergeFormats(st.DB); err != nil {
		logger.Error("mise en commun des formats personnalisés", "err", err)
	} else if len(rep.Copied)+len(rep.Renamed) > 0 {
		_ = st.SetSetting("config.edited", time.Now().UTC().Format(time.RFC3339))
		logger.Info("formats personnalisés mis en commun", "identiques", rep.Same, "copiés", len(rep.Copied), "dédoublés", strings.Join(rep.Renamed, ", "))
	}
	// Profils de qualité : même mise en commun, une fois les formats alignés.
	if copied, renamed, err := cfgedit.MergeProfiles(st.DB); err != nil {
		logger.Error("mise en commun des profils de qualité", "err", err)
	} else if len(copied)+len(renamed) > 0 {
		logger.Info("profils de qualité mis en commun", "copiés", strings.Join(copied, ", "), "dédoublés", strings.Join(renamed, ", "))
	}

	hook, err := cfg.DiscordWebhookURL()
	if err != nil {
		logger.Warn("webhook Discord ignoré", "err", err)
	}
	dc := notify.NewDiscord(hook)

	disp := &notify.Dispatcher{D: dc, Log: logger, Load: func() notify.Prefs { return web.LoadPrefs(st) }}

	runner := &jobs.Runner{Cfg: cfg, Store: st, Notify: dc, Disp: disp, Log: logger, Version: Version}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	restart := false
	srv, err := web.New(web.Deps{Cfg: cfg, Store: st, Log: logger, Notify: dc, Disp: disp, Version: Version, Auto: runner.Automation, Search: runner,
		TMDBEpisodes: tmdbEpisodes(cfg), Tasks: runner.RunTask, Logs: logs, Restart: func() { restart = true; stop() }})
	if err != nil {
		return err
	}

	runnerDone := make(chan struct{})
	go func() { defer close(runnerDone); runner.Run(ctx) }()
	go disp.Emit(ctx, notify.Message{Event: "startup", Title: "mediahub démarré", Fields: []notify.Field{{Key: "detail", Name: "Version", Value: "Version " + Version}}})

	telShutdown, telWrap, err := telemetry.Setup(ctx, cfg.Telemetry.OTLPEndpoint, Version)
	if err != nil {
		return fmt.Errorf("télémétrie : %w", err)
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = telShutdown(c)
	}()
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           telWrap(srv.Handler()),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      4 * time.Minute, // recherches interactive (90 s) et manuelle (3 min)
		IdleTimeout:       2 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	logger.Info("mediahub démarré", "version", Version, "listen", cfg.Listen)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		logger.Info("arrêt demandé")
		// systemd tue au bout de 25 s sans rien dire : on sort avant, en écrivant ce qui bloquait.
		time.AfterFunc(20*time.Second, func() {
			logger.Error("arrêt trop long, sortie forcée")
			_ = pprof.Lookup("goroutine").WriteTo(os.Stderr, 1)
			if restart {
				os.Exit(1) // comme ci-dessous : systemd doit relancer
			}
			os.Exit(0)
		})
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(sctx); err != nil {
			logger.Warn("arrêt : requêtes encore en cours, fermées", "err", err)
			_ = httpSrv.Close()
		}
		select { // laisser la tâche en cours finir avant de fermer la base
		case <-runnerDone:
		case <-time.After(5 * time.Second):
		}
		if restart {
			return errors.New("redémarrage demandé (restauration d'une sauvegarde)") // code ≠ 0 : systemd relance le service
		}
		return nil
	}
}

// tmdbEpisodes renvoie la lecture des épisodes TMDB, ou nil si aucune clé n'est configurée.
func tmdbEpisodes(cfg *config.Config) func(context.Context, int) ([]tmdb.Episode, error) {
	key, err := cfg.TMDBKey()
	if err != nil || key == "" {
		return nil
	}
	c := tmdb.New(key)
	return c.Episodes
}

func cmdBackup(args []string) error {
	cfg, _, err := loadFlags("backup", args, nil)
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	path, err := backup.Run(st.DB, cfg.Backup.Dir, cfg.Backup.Keep, time.Now())
	if err != nil {
		return err
	}
	fmt.Println("sauvegarde créée et vérifiée:", path)
	return nil
}

// cmdRefreshEpisodes lance l'actualisation des épisodes à la demande et affiche le bilan (séries divergentes comprises).
func cmdRefreshEpisodes(args []string) error {
	cfg, _, err := loadFlags("refresh-episodes", args, nil)
	if err != nil {
		return err
	}
	key, err := cfg.TMDBKey()
	if err != nil || key == "" {
		return fmt.Errorf("clé TMDB absente (tmdb.api_key_file): %v", err)
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	client := tmdb.New(key)
	rep, err := renumber.MigrateAll(context.Background(), st.DB, client.Episodes)
	if err != nil {
		return err
	}
	if err := st.SetSetting("numbering.pending", rep.Pending()); err != nil {
		return err
	}
	fmt.Printf("numérotation TMDB : %d séries migrées, %d en attente, %d bloquées\n", len(rep.Done), len(rep.Waiting), len(rep.Blocked))
	for _, t := range rep.Done {
		fmt.Println("  migrée :", t)
	}
	if p := rep.Pending(); p != "" {
		fmt.Println("  à venir :", p)
	}
	sum, err := tmdb.RefreshEpisodes(context.Background(), st.DB, client)
	if err != nil {
		return err
	}
	fmt.Printf("%d séries examinées, %d épisodes ajoutés, %d erreurs\n", sum.Series, sum.Added, sum.Errors)
	for _, t := range sum.Divergent {
		fmt.Println("  numérotation divergente (non mise à jour) :", t)
	}
	return nil
}

func cmdSetPassword(args []string) error {
	var user *string
	cfg, _, err := loadFlags("set-password", args, func(fs *flag.FlagSet) {
		user = fs.String("user", "admin", "nom d'utilisateur")
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Mot de passe (une ligne, 8 caractères minimum) :")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return fmt.Errorf("mot de passe non fourni")
	}
	hash, err := auth.HashPassword(strings.TrimRight(line, "\r\n"))
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.UpsertUser(*user, hash); err != nil {
		return err
	}
	fmt.Println("utilisateur enregistré:", *user)
	return nil
}

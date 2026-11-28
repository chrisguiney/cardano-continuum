-- | Replays TLA+ traces of the governance models (models/specs/committee,
-- and governance-change's HardFork.tla) against the Haskell code
-- extracted from the Agda formal ledger spec (formal-ledger-specifications
-- f8059737f1db, as master-artifacts 9d5f0538 generates it), and fails on
-- any step where the two disagree.
--
-- The input is the script `continuum conform` writes (internal/conform):
-- one "config" line, then per trace a "trace" line and its steps:
--
-- > block KIND SEAT CHOICE           a block the model forged: LEDGER accepts
-- > refuse KIND SEAT LEDGER PEND...   a refused submission; LEDGER is 1 when
-- >                                   the model's ledger layer accepted it
-- > tick OKA HELD GONE ON MEM FON FMEM  a boundary (EPOCH)
-- > rollback                         the node dropped the last item
--
-- A HardFork.tla script starts with "hfconfig" and has the steps
--
-- > land K PREV VER OK    a proposal (hf: TriggerHardFork VER.0, pc: a
-- >                       ChangePParams) naming action PREV (0 for the
-- >                       root); OK is the model's verdict (GOV-Propose)
-- > approve ID            the votes on ID pass: the committee's one seat
-- >                       votes yes (GOV-Vote)
-- > boundary PV HF PC FPV FHF FPC GONE  a boundary: the version and the
-- >                       hard-fork and parameter-change roots in force
-- >                       after it, those it ratified, what it removed
--
-- There one committee seat (ccMinSize 1) is authorised at genesis and the
-- DReps' and pools' thresholds are 0, so an action passes exactly when the
-- seat voted yes; action i is (i,0), the i-th proposal the ledger accepted.
--
-- A transaction is LEDGER-V's CERTS (certsStep, with allColdCreds) then
-- GOVS (govStep) on the certificate state after the certificates
-- (Ledger.lagda.md). A boundary is EPOCH's governance part
-- (Epoch.lagda.md): the enact state ratified at the boundary before
-- becomes current, what it removed goes, and RATIFIES (ratifyStep) runs
-- over the rest. Seat s's cold credential is key hash 100 + s, its hot key
-- 200 + s; A is action (1,0), Env's action E is (2,0).
module Main (main) where

import Control.Monad (unless, when)
import Data.IORef
import Data.List (sort)
import Data.Ratio ((%))
import System.Exit (exitFailure)
import System.IO (hPutStrLn, stderr)
import qualified Data.Text as T

import MAlonzo.Code.Ledger.Conway.Foreign.API

-- | The model's constants a script names on its config line.
data Config = Config
  { seats :: Integer
  , minSize :: Integer
  , life :: Integer
  , terms :: [Integer]
  , env :: String
  , passes :: Bool
  , start :: Integer
  , hfmode :: Bool
  }

-- | The ledger state the replay carries: the epoch, the certificate and
-- governance states, the enact state in force and the last boundary's
-- ratification (its enact state and the actions it removed).
data St = St
  { epoch :: Integer
  , certs :: CertState
  , gov :: GovState
  , es :: EnactState
  , fut :: (EnactState, [GovActionID])
  , nextId :: Integer
  }

cold, hot :: Integer -> Credential
cold s = KeyHashObj (100 + s)
hot s = KeyHashObj (200 + s)

aId, eId :: GovActionID
aId = (1, 0)
eId = (2, 0)

-- | Thresholds: the DReps and pools always pass A (a governance-group
-- change, no security group); Env's action passes exactly when the
-- config says so. With no DRep or pool stake a threshold of 0 is met and
-- one of 1 is not (Ratify.lagda.md acceptedByDRep, acceptedBySPO).
pparams :: Config -> PParams
pparams c = MkPParams
  { ppMaxBlockSize = 65536, ppMaxTxSize = 16384, ppMaxHeaderSize = 1100
  , ppMaxTxExUnits = (10000000, 10000000000), ppMaxBlockExUnits = (50000000, 40000000000)
  , ppMaxValSize = 5000, ppMaxCollateralInputs = 3, ppPv = (10, 0), ppA = 44, ppB = 155381
  , ppKeyDeposit = 2000000, ppPoolDeposit = 500000000, ppMonetaryExpansion = 3 % 1000
  , ppTreasuryCut = 1 % 5, ppCoinsPerUTxOByte = 4310, ppPrices = ()
  , ppMinFeeRefScriptCoinsPerByte = 15, ppMaxRefScriptSizePerTx = 204800
  , ppMaxRefScriptSizePerBlock = 1048576, ppRefScriptCostStride = 25600
  , ppRefScriptCostMultiplier = 6 % 5, ppMinUTxOValue = 0, ppEmax = 18, ppNopt = 500
  , ppA0 = 3 % 10, ppCollateralPercentage = 150
  , ppCostmdlsAssoc = MkLanguageCostModels []
  , ppPoolThresholds = MkPoolThresholds { q1 = e, q2a = e, q2b = e, q4 = 0, q5 = 0 }
  , ppDrepThresholds = MkDrepThresholds
      { p1 = e, p2a = e, p2b = e, p3 = 0, p4 = 0, p5a = 0, p5b = 0, p5c = 0, p5d = 0, p6 = 0 }
  , ppCcMinSize = minSize c, ppCcMaxTermLength = 1000, ppGovActionLifetime = life c
  , ppGovActionDeposit = 0, ppDrepDeposit = 0, ppDrepActivity = 20
  }
  where e = if passes c then 0 else 1

noUpdate :: PParamsUpdate
noUpdate = MkPParamsUpdate
  Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing
  Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing
  Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing Nothing
  Nothing Nothing

action :: Config -> GovAction -> GovActionState
action c a = MkGovActionState
  { gasVotes = GovVotes (MkHSMap []) (MkHSMap []) (MkHSMap [])
  , gasReturnAddr = RewardAddress 0 (KeyHashObj 1)
  , gasExpiresIn = life c
  , gasAction = a
  , gasPrevAction = (0, 0)
  }

-- | Genesis: the committee is every seat, quorum two thirds; A (and Env's
-- action) are held, in govActionPriority order (Gov.lagda.md).
genesis :: Config -> St
genesis c = St
  { epoch = 0
  , certs = MkCertState
      (MkDState (MkHSMap []) (MkHSMap []) (MkHSMap []) (MkHSMap []))
      (MkPState (MkHSMap []) (MkHSMap []) (MkHSMap []))
      (MkGState (MkHSMap []) (MkHSMap hotKeys) (MkHSMap []))
  , gov = if hfmode c then [] else envAction ++ [(aId, action c pcAction)]
  , es = es0
  , fut = (es0, [])
  , nextId = 0
  }
  where
    es0 = MkEnactState
      { esCc = (Just (MkHSMap [(cold s, t) | (s, t) <- zip [1 ..] (terms c)], 2 % 3), (0, 0))
      , esConstitution = ((0, Nothing), (0, 0))
      , esPv = ((start c, 0), (0, 0))
      , esPparams = (pparams c, (0, 0))
      , esWithdrawals = MkHSMap []
      }
    hotKeys = [(cold 1, Just (hot 1)) | hfmode c]
    envAction = case env c of
      "noconf" -> [(eId, action c NoConfidence)]
      "remove" -> [(eId, action c (UpdateCommittee (MkHSMap []) (MkHSSet [cold (seats c)]) (2 % 3)))]
      _ -> []

pcAction :: GovAction
pcAction = ChangePParams noUpdate { ppuDrepActivity = Just 21 }

-- | GOV-Propose of a HardFork.tla proposal, as the ledger's next action.
propose :: Config -> St -> String -> Integer -> Integer -> Either String St
propose c st k prev ver = do
  let ga = if k == "hf" then TriggerHardFork (ver, 0) else pcAction
      p = MkGovProposal ga (prev, 0) Nothing 0 (RewardAddress 0 (KeyHashObj 1)) (Anchor (T.pack "") 0)
      n = nextId st + 1
      ge = MkGovEnv n (epoch st) (pparams c) Nothing (es st) (certs st) (MkHSSet [KeyHashObj 1])
  g' <- result (govStep ge (gov st) [Right p])
  pure st { gov = g', nextId = n }

-- | The committee seat's yes vote on action i (GOV-Vote).
approve :: Config -> St -> Integer -> Either String St
approve c st i = do
  let v = MkGovVote (i, 0) (CC, hot 1) Yes Nothing
      ge = MkGovEnv 0 (epoch st) (pparams c) Nothing (es st) (certs st) (MkHSSet [])
  g' <- result (govStep ge (gov st) [Left v])
  pure st { gov = g' }

-- | The version and the hard-fork and parameter-change roots of x.
roots :: EnactState -> (Integer, Integer, Integer)
roots x = (fst (fst (esPv x)), fst (snd (esPv x)), fst (snd (esPparams x)))

-- | A transaction of the model: its certificate and its vote.
txOf :: String -> Integer -> String -> ([DCert], [GovVote])
txOf kind s choice = (cs, vs)
  where
    cs = case kind of
      k | k `elem` ["auth", "both"] -> [Ccreghot (cold s) (Just (hot s))]
      "resign" -> [Ccreghot (cold s) Nothing]
      _ -> []
    vs = [MkGovVote aId (CC, hot s) (voteOf choice) Nothing | kind `elem` ["vote", "both"]]
    voteOf "no" = No
    voteOf "abs" = Abstain
    voteOf _ = Yes

-- | allColdCreds (Ledger.lagda.md): the enacted committee's cold
-- credentials and those any held UpdateCommittee proposes.
coldCreds :: St -> [Credential]
coldCreds st = enacted ++ concatMap proposed (gov st)
  where
    enacted = case fst (esCc (es st)) of
      Just (MkHSMap m, _) -> map fst m
      Nothing -> []
    proposed (_, g) = case gasAction g of
      UpdateCommittee (MkHSMap new) _ _ -> map fst new
      _ -> []

-- | LEDGER-V's CERTS and GOVS parts on st.
ledger :: Config -> St -> ([DCert], [GovVote]) -> Either String St
ledger c st (cs, vs) = do
  let pp = pparams c
      ce = MkCertEnv (epoch st) pp vs (MkHSMap []) (MkHSSet (coldCreds st))
  cs' <- result (certsStep ce (certs st) cs)
  let ge = MkGovEnv 9 (epoch st) pp Nothing (es st) cs' (MkHSSet [])
  g' <- result (govStep ge (gov st) (map Left vs))
  pure st { certs = cs', gov = g' }

result :: Show e => ComputationResult e a -> Either String a
result (Success a) = Right a
result (Failure e) = Left (show e)

-- | EPOCH's governance part at the boundary into epoch st + 1.
boundary :: St -> (St, Bool)
boundary st = (st', okA)
  where
    e = epoch st + 1
    (esF, removed) = fut st
    held = [p | p@(i, _) <- gov st, i `notElem` removed]
    renv = MkRatifyEnv (StakeDistrs (MkHSMap []) (MkHSMap [])) e (MkHSMap [])
             (gsCcHotKeys (gState (certs st))) 0 (MkHSMap []) (MkHSMap [])
    okA = maybe False (acceptedByCC renv esF) (lookup aId held)
    out = case ratifyStep renv (MkRatifyState esF (MkHSSet []) False) held of
      Success r -> r
      Failure _ -> error "ratifyStep is total"
    MkHSSet gone = rsRemoved out
    st' = st { epoch = e, gov = held, es = esF, fut = (rsEnactState out, map fst gone) }

committeeOf :: EnactState -> (Bool, [Integer])
committeeOf x = case fst (esCc x) of
  Just (MkHSMap m, _) -> (True, sort [n - 100 | (KeyHashObj n, _) <- m])
  Nothing -> (False, [])

-- | The replay's tallies and its disagreements.
data Tally = Tally { checked :: Int, bad :: [String] }

main :: IO ()
main = do
  ls <- lines <$> getContents
  tally <- newIORef (Tally 0 [])
  cfg <- newIORef Nothing
  stack <- newIORef []
  name <- newIORef ""
  let note ok what = do
        n <- readIORef name
        modifyIORef' tally (\t -> t { checked = checked t + 1
                                    , bad = if ok then bad t else (n ++ ": " ++ what) : bad t })
      top = head <$> readIORef stack
      push s = modifyIORef' stack (s :)
      replace s = modifyIORef' stack (\xs -> s : drop 1 xs)
  mapM_ (step cfg stack name note top push replace . words) ls
  Tally n errs <- readIORef tally
  putStrLn ("agda replay: " ++ show n ++ " steps checked, " ++ show (length errs) ++ " disagreements")
  mapM_ (hPutStrLn stderr) (reverse errs)
  unless (null errs) exitFailure
  where
    step cfg stack name note top push replace ws = case ws of
      ("config" : kvs) -> writeIORef cfg (Just (parseConfig kvs))
      ("hfconfig" : kvs) -> writeIORef cfg (Just (parseFork kvs))
      ["land", k, prev, ver, ok] -> do
        Just c <- readIORef cfg
        st <- top
        case propose c st k (read prev) (read ver) of
          Right st' -> note (ok == "1") ("land " ++ unwords [k, prev, ver] ++ ": spec accepts, model refuses")
                         >> when (ok == "1") (replace st')
          Left why -> note (ok == "0") ("land " ++ unwords [k, prev, ver] ++ ": spec refuses: " ++ why)
      ["approve", i] -> do
        Just c <- readIORef cfg
        st <- top
        when ((read i, 0) `elem` map fst (gov st)) $
          case approve c st (read i) of
            Right st' -> note True "" >> replace st'
            Left why -> note False ("approve " ++ i ++ ": spec refuses the vote: " ++ why)
      ["boundary", pv, hf, pc, fpv, fhf, fpc, gone] -> do
        st <- top
        let (st', _) = boundary st
            want = (read pv, read hf, read pc)
            wantF = (read fpv, read fhf, read fpc)
        note (roots (es st') == want)
          ("tick into " ++ show (epoch st') ++ ": in force " ++ show (roots (es st')) ++ ", model " ++ show want)
        note (roots (fst (fut st')) == wantF)
          ("tick into " ++ show (epoch st') ++ ": ratified " ++ show (roots (fst (fut st'))) ++ ", model " ++ show wantF)
        note (sort (map fst (snd (fut st'))) == csv gone)
          ("tick into " ++ show (epoch st') ++ ": removed " ++ show (snd (fut st')) ++ ", model " ++ gone)
        replace st'
      ["trace", n] -> do
        Just c <- readIORef cfg
        writeIORef name n
        writeIORef stack [genesis c]
      ["block", k, s, ch] -> do
        Just c <- readIORef cfg
        st <- top
        case ledger c st (txOf k (read s) ch) of
          Right st' -> note True "" >> push st'
          Left why -> note False ("block " ++ unwords [k, s, ch] ++ " refused by the spec: " ++ why)
      ("refuse" : k : s : led : pend) -> do
        Just c <- readIORef cfg
        st <- top
        let ahead = foldl (\acc t -> acc >>= \x -> ledger c x t) (Right st) (triples pend)
        case ahead of
          Left why -> note False ("mempool ahead of a refusal refused by the spec: " ++ why)
          Right st1 -> do
            let got = either (const False) (const True) (ledger c st1 (txOf k (read s) "yes"))
            note (got == (led == "1"))
              ("refuse " ++ unwords [k, s] ++ ": model ledger " ++ led ++ ", spec accepts " ++ show got)
      ["tick", oka, held, gone, on, mem, fon, fmem] -> do
        st <- top
        let (st', okA) = boundary st
            ids = sort . map (fst . fst)
        note (committeeOf (es st') == (on == "1", csv mem))
          ("tick into " ++ show (epoch st') ++ ": committee " ++ show (committeeOf (es st')))
        note (ids (gov st') == csv held) ("tick: held " ++ show (ids (gov st')))
        when ((1 :: Integer) `elem` csv held) $
          note (okA == (oka == "1")) ("tick: AcceptedByCC " ++ show okA ++ ", model " ++ oka)
        note (sort (map fst (snd (fut st'))) == csv gone) ("tick: removed " ++ show (snd (fut st')))
        note (committeeOf (fst (fut st')) == (fon == "1", csv fmem))
          ("tick: ratified committee " ++ show (committeeOf (fst (fut st'))))
        push st'
      ["rollback"] -> modifyIORef' stack (\s -> if length s > 1 then tail s else s)
      ("#" : _) -> pure ()
      [] -> pure ()
      _ -> hPutStrLn stderr ("agda replay: bad line: " ++ unwords ws) >> exitFailure
    csv "-" = []
    csv xs = map read (splitOn xs)
    splitOn xs = case break (== ',') xs of
      (a, []) -> [a]
      (a, _ : b) -> a : splitOn b
    triples (k : s : ch : rest) = txOf k (read s) ch : triples rest
    triples _ = []

parseConfig :: [String] -> Config
parseConfig kvs = Config
  { seats = read (get kvs "seats"), minSize = read (get kvs "minsize"), life = read (get kvs "life")
  , terms = map read (words (map comma (get kvs "terms"))), env = get kvs "env"
  , passes = get kvs "passes" == "1", start = 10, hfmode = False }
  where
    comma ',' = ' '
    comma x = x

parseFork :: [String] -> Config
parseFork kvs = Config
  { seats = 1, minSize = 1, life = read (get kvs "life"), terms = [1000], env = "none"
  , passes = True, start = read (get kvs "start"), hfmode = True }

get :: [String] -> String -> String
get kvs k = maybe (error ("config: no " ++ k)) id (lookup k [(a, drop 1 b) | kv <- kvs, let (a, b) = break (== '=') kv])
